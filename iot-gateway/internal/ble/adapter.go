package ble

import (
	"context"
	"log/slog"
	"sort"
	"sync"
	"time"

	"firerouter-iot/internal/adapter"
	"firerouter-iot/internal/bus"
	"firerouter-iot/internal/model"
)

// Adapter implements the BLE protocol adapter over BlueZ D-Bus (or the fake
// simulation backend). See docs/CONTRACT.md §3.5, §5.1.
type Adapter struct {
	cfg     Config
	handler adapter.InboundHandler
	logger  *slog.Logger

	publisherMu sync.Mutex
	publisher   func(bus.Event)

	mu      sync.RWMutex
	backend backend

	// Runtime-mutable settings (refreshed by ApplySettings).
	enabled          bool
	periodicScan     bool
	scanDurationSec  int
	scanIntervalSec  int
	onlineTimeoutSec int

	// Status snapshot.
	avail      bool
	state      string
	reasonCode string
	errMsg     string
	ctrl       ControllerInfo

	// Scan state.
	scanMu           sync.Mutex
	scanning         bool
	scanCtx          context.Context
	scanCancel       context.CancelFunc
	scanWG           sync.WaitGroup
	scanStartedAt    int64
	scanActiveDurSec int
	scanAuto         bool
	lastScanAt       int64

	// Discovered device cache.
	results        map[string]ScanResult
	reportedOnline map[string]bool

	// Recovery bookkeeping.
	recoverMu     sync.Mutex
	lastAttemptAt int64
	attempts      int
	lastOK        bool
	lastSteps     []RecoveryStep
	lastResult    *RecoveryResult

	// Lifecycle.
	stopCtx        context.Context
	stopCancel     context.CancelFunc
	periodicCancel context.CancelFunc
	onlineCancel   context.CancelFunc
}

// New builds a BLE adapter. handler may be nil (e.g. standalone CLI); the
// bus event publisher is attached later via SetEventPublisher.
func New(cfg Config, handler adapter.InboundHandler, logger *slog.Logger) *Adapter {
	if logger == nil {
		logger = slog.Default()
	}
	cfg = normalizeConfig(cfg)

	a := &Adapter{
		cfg:              cfg,
		handler:          handler,
		logger:           logger,
		enabled:          cfg.Enabled,
		periodicScan:     cfg.PeriodicScan,
		scanDurationSec:  cfg.ScanDurationSec,
		scanIntervalSec:  cfg.ScanIntervalSec,
		onlineTimeoutSec: cfg.OnlineTimeoutSec,
		results:          map[string]ScanResult{},
		reportedOnline:   map[string]bool{},
	}
	return a
}

// Name returns the protocol name.
func (a *Adapter) Name() string { return "ble" }

// SetEventPublisher attaches the in-process bus publisher (EvBleStatus etc.).
func (a *Adapter) SetEventPublisher(p func(bus.Event)) {
	a.publisherMu.Lock()
	a.publisher = p
	a.publisherMu.Unlock()
}

// ApplySettings applies runtime-mutable BLE settings from the persisted
// Settings.BLE. It is thread-safe; enabling/disabling or re-tuning the scan
// timers takes effect immediately.
func (a *Adapter) ApplySettings(enabled, periodicScan bool, scanDurationSec, scanIntervalSec, onlineTimeoutSec int) {
	a.mu.Lock()
	a.enabled = enabled
	a.periodicScan = periodicScan
	a.scanDurationSec = clampedInt(scanDurationSec, 8)
	a.scanIntervalSec = clampedInt(scanIntervalSec, 60)
	a.onlineTimeoutSec = clampedInt(onlineTimeoutSec, 90)
	a.mu.Unlock()

	a.stopPeriodic()
	if !enabled {
		// true→false: stop the active scan and the offline watcher as well.
		a.stopOnlineTimer()
		_ = a.StopScan()
	} else {
		a.reconfigureTimers()
	}
	a.publishStatus()
}

// normalizeConfig fills defaults and lower bounds.
func normalizeConfig(cfg Config) Config {
	if cfg.HCI == "" {
		cfg.HCI = "hci0"
	}
	if cfg.HelperPath == "" {
		cfg.HelperPath = "/usr/local/libexec/firerouter-iot-helper"
	}
	if cfg.SudoPath == "" {
		cfg.SudoPath = "sudo"
	}
	cfg.ScanDurationSec = clampedInt(cfg.ScanDurationSec, 8)
	cfg.ScanIntervalSec = clampedInt(cfg.ScanIntervalSec, 60)
	cfg.OnlineTimeoutSec = clampedInt(cfg.OnlineTimeoutSec, 90)
	if cfg.RecoverCooldownSec <= 0 {
		cfg.RecoverCooldownSec = 30
	}
	return cfg
}

// backendName returns the backend label for Status.
func (a *Adapter) backendName() string {
	if a.cfg.Fake {
		return "fake"
	}
	return "bluez-dbus"
}

// Start initializes the backend and background tracking.
func (a *Adapter) Start(ctx context.Context) error {
	a.mu.Lock()
	if a.stopCtx != nil {
		a.mu.Unlock()
		return nil // already started
	}
	a.stopCtx, a.stopCancel = context.WithCancel(ctx)
	a.mu.Unlock()

	a.buildBackend()
	a.probe()

	a.mu.RLock()
	enabled := a.enabled
	a.mu.RUnlock()

	if enabled {
		a.reconfigureTimers()
	}
	a.publishStatus()
	return nil
}

// Stop releases transport resources and stops background goroutines.
func (a *Adapter) Stop(_ context.Context) error {
	a.stopPeriodic()
	a.stopOnlineTimer()

	a.scanMu.Lock()
	if a.scanCancel != nil {
		a.scanCancel()
	}
	a.scanMu.Unlock()
	a.scanWG.Wait()

	a.mu.Lock()
	if a.backend != nil {
		a.backend.Close()
		a.backend = nil
	}
	if a.stopCancel != nil {
		a.stopCancel()
	}
	a.mu.Unlock()
	return nil
}

// buildBackend creates the concrete backend.
func (a *Adapter) buildBackend() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg.Fake {
		a.backend = newFakeBackend(a.cfg.HCI, a.logger)
	} else {
		a.backend = newBlueZBackend(a.cfg, a.logger)
	}
}

// probe refreshes availability and controller info from the backend.
func (a *Adapter) probe() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.backend == nil {
		a.avail = false
		a.state = StateInitializing
		a.reasonCode = ReasonUnavailable
		a.errMsg = "backend not initialized"
		return
	}
	avail, reason, detail, ctrl := a.backend.Probe()
	a.avail = avail
	a.ctrl = ctrl
	switch {
	case avail:
		if a.cfg.Fake {
			a.state = StateFake
		} else {
			a.state = StateAvailable
		}
		a.reasonCode = ""
		a.errMsg = ""
	case reason == ReasonNoController:
		a.state = StateNoController
		a.reasonCode = reason
		a.errMsg = detail
	case reason == ReasonDisabled:
		a.state = StateDisabled
		a.reasonCode = reason
		a.errMsg = detail
	case reason == ReasonDbusUnavailable:
		a.state = StateUnavailable
		a.reasonCode = reason
		a.errMsg = detail
	default:
		a.state = StateUnavailable
		a.reasonCode = reason
		a.errMsg = detail
	}
	if detail != "" && a.errMsg == "" {
		a.errMsg = detail
	}
}

// reconfigureTimers starts/stops periodic scan and online-timeout goroutines.
func (a *Adapter) reconfigureTimers() {
	a.mu.RLock()
	enabled, periodic := a.enabled, a.periodicScan
	a.mu.RUnlock()
	if !enabled || a.stopCtx == nil {
		return
	}
	if periodic {
		a.startPeriodic()
	}
	a.startOnlineTimer()
}

// startPeriodic launches the periodic discovery scanner.
func (a *Adapter) startPeriodic() {
	a.stopPeriodic()
	a.mu.Lock()
	ctx, cancel := context.WithCancel(a.stopCtx)
	a.periodicCancel = cancel
	interval := a.scanIntervalSec
	duration := a.scanDurationSec
	a.mu.Unlock()

	a.wgGo(func() {
		t := time.NewTicker(time.Duration(interval) * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				_ = a.startScan(time.Duration(duration)*time.Second, true)
			}
		}
	})
}

// stopPeriodic cancels the periodic scanner.
func (a *Adapter) stopPeriodic() {
	a.mu.Lock()
	c := a.periodicCancel
	a.periodicCancel = nil
	a.mu.Unlock()
	if c != nil {
		c()
	}
}

// startOnlineTimer watches for devices that disappeared beyond the timeout.
func (a *Adapter) startOnlineTimer() {
	a.stopOnlineTimer()
	a.mu.Lock()
	ctx, cancel := context.WithCancel(a.stopCtx)
	a.onlineCancel = cancel
	a.mu.Unlock()

	a.wgGo(func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.checkOnlineTimeout()
			}
		}
	})
}

// stopOnlineTimer cancels the offline watcher.
func (a *Adapter) stopOnlineTimer() {
	a.mu.Lock()
	c := a.onlineCancel
	a.onlineCancel = nil
	a.mu.Unlock()
	if c != nil {
		c()
	}
}

// wgGo runs a goroutine tracked for lifecycle.
func (a *Adapter) wgGo(fn func()) {
	go fn()
}

// checkOnlineTimeout reports offline for devices seen online but not heard
// within OnlineTimeoutSec.
func (a *Adapter) checkOnlineTimeout() {
	a.mu.RLock()
	timeout := a.onlineTimeoutSec
	a.mu.RUnlock()
	now := time.Now().UnixMilli()

	a.mu.Lock()
	var offline []string
	for addr, on := range a.reportedOnline {
		if !on {
			continue
		}
		res, ok := a.results[addr]
		if !ok || now-res.LastSeen > int64(timeout)*1000 {
			offline = append(offline, addr)
		}
	}
	a.mu.Unlock()

	for _, addr := range offline {
		a.reportAvailability(addr, false, nil)
		a.mu.Lock()
		delete(a.reportedOnline, addr)
		a.mu.Unlock()
	}
}

// StartScan begins a discovery scan of the given duration. Only one scan runs
// at a time; an active scan keeps its current state.
func (a *Adapter) StartScan(duration time.Duration) error {
	return a.startScan(duration, false)
}

// startScan begins a scan; auto marks a periodic (background) scan.
func (a *Adapter) startScan(duration time.Duration, auto bool) error {
	a.mu.RLock()
	if !a.enabled {
		a.mu.RUnlock()
		return &adapter.ErrUnavailable{Protocol: "ble", Reason: ReasonDisabled, Detail: "BLE adapter disabled by settings"}
	}
	be := a.backend
	a.mu.RUnlock()

	if be == nil {
		return &adapter.ErrUnavailable{Protocol: "ble", Reason: ReasonUnavailable, Detail: "backend not initialized"}
	}
	if err := a.assertAvailable(); err != nil {
		return err
	}

	a.scanMu.Lock()
	if a.scanning {
		a.scanMu.Unlock()
		return nil
	}
	a.scanCtx, a.scanCancel = context.WithCancel(context.Background())
	a.scanning = true
	a.scanStartedAt = time.Now().UnixMilli()
	a.scanActiveDurSec = int(duration.Seconds())
	a.scanAuto = auto
	a.scanMu.Unlock()

	onObs := func(res ScanResult) { a.observe(res) }

	a.scanWG.Add(1)
	go func() {
		defer a.scanWG.Done()
		defer func() {
			a.scanMu.Lock()
			a.scanning = false
			a.scanMu.Unlock()
			a.mu.Lock()
			a.lastScanAt = time.Now().UnixMilli()
			a.mu.Unlock()
			a.publishStatus()
		}()
		if err := be.StartScan(a.scanCtx, duration, onObs); err != nil {
			a.logger.Warn("bluez scan failed", "error", err)
		}
	}()

	a.mu.Lock()
	a.lastScanAt = time.Now().UnixMilli()
	a.mu.Unlock()
	a.publishStatus()
	return nil
}

// StopScan cancels the active scan, if any.
func (a *Adapter) StopScan() error {
	a.scanMu.Lock()
	c := a.scanCancel
	scanning := a.scanning
	a.scanMu.Unlock()
	if scanning && c != nil {
		c()
	}
	a.mu.RLock()
	be := a.backend
	a.mu.RUnlock()
	if be != nil {
		be.StopScan()
	}
	a.scanWG.Wait()
	return nil
}

// ScanResults returns cached discovered devices sorted by RSSI descending.
func (a *Adapter) ScanResults() []ScanResult {
	a.mu.RLock()
	out := make([]ScanResult, 0, len(a.results))
	for _, r := range a.results {
		out = append(out, r)
	}
	a.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].RSSI > out[j].RSSI })
	return out
}

// Discover returns current device candidates. Unavailable backends return
// ErrUnavailable.
func (a *Adapter) Discover(ctx context.Context) ([]adapter.DeviceCandidate, error) {
	if err := a.assertAvailable(); err != nil {
		return nil, err
	}
	var out []adapter.DeviceCandidate
	for _, r := range a.ScanResults() {
		rssi := r.RSSI
		out = append(out, adapter.DeviceCandidate{
			Protocol: "ble",
			Address:  r.Address,
			Name:     r.Name,
			RSSI:     &rssi,
			Services: r.Services,
			Extra: map[string]any{
				"address_type": r.AddressType,
				"connectable":  r.Connectable,
			},
		})
	}
	return out, nil
}

// Command dispatches a command to a registered BLE device.
func (a *Adapter) Command(ctx context.Context, dev *model.Device, cmd adapter.Command) error {
	return a.command(ctx, dev, cmd)
}

// Status returns a snapshot of the adapter status per §3.5.
func (a *Adapter) Status() Status {
	a.mu.RLock()
	defer a.mu.RUnlock()

	scan := ScanState{
		StartedAt:   a.scanStartedAt,
		DurationSec: a.scanActiveDurSec,
		Auto:        a.scanAuto,
	}
	a.scanMu.Lock()
	scan.Scanning = a.scanning
	if a.scanning {
		elapsed := time.Now().UnixMilli() - a.scanStartedAt
		remaining := a.scanActiveDurSec*1000 - int(elapsed)
		if remaining < 0 {
			remaining = 0
		}
		scan.RemainingSec = remaining / 1000
	}
	a.scanMu.Unlock()

	nextAllowed := int64(0)
	if a.lastAttemptAt > 0 {
		nextAllowed = a.lastAttemptAt + int64(a.cfg.RecoverCooldownSec)*1000
	}

	return Status{
		Enabled:     a.enabled,
		Available:   a.avail,
		State:       a.state,
		StateValues: StateValues(),
		Backend:     a.backendName(),
		Controller:  a.ctrl,
		Error:       a.errMsg,
		ReasonCode:  a.reasonCode,
		Recovery: RecoveryStatus{
			Supported:     true,
			Attempts:      a.attempts,
			LastAttemptAt: a.lastAttemptAt,
			LastOK:        a.lastOK,
			LastSteps:     a.lastSteps,
			CooldownSec:   a.cfg.RecoverCooldownSec,
			NextAllowedAt: nextAllowed,
		},
		Scan:            scan,
		DiscoveredCount: len(a.results),
		Tracking: TrackingInfo{
			PeriodicScan:     a.periodicScan,
			IntervalSec:      a.scanIntervalSec,
			OnlineTimeoutSec: a.onlineTimeoutSec,
		},
		LastScanAt: a.lastScanAt,
	}
}

// assertAvailable returns an ErrUnavailable if the backend is not usable.
func (a *Adapter) assertAvailable() error {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.avail {
		return nil
	}
	return &adapter.ErrUnavailable{
		Protocol: "ble",
		Reason:   a.reasonCode,
		Detail:   a.errMsg,
	}
}

// observe merges one discovery observation into the cache and reports
// availability + meta inbound.
func (a *Adapter) observe(res ScanResult) {
	if res.Address == "" {
		return
	}
	now := time.Now().UnixMilli()
	a.mu.Lock()
	prev, ok := a.results[res.Address]
	if !ok {
		res.FirstSeen = now
		res.LastSeen = now
		res.SeenCount = 1
	} else {
		res.FirstSeen = prev.FirstSeen
		res.LastSeen = now
		res.SeenCount = prev.SeenCount + 1
		if res.Name == "" {
			res.Name = prev.Name
		}
		if res.AddressType == "" {
			res.AddressType = prev.AddressType
		}
		if len(res.Services) == 0 {
			res.Services = prev.Services
		}
		if res.RSSI == 0 {
			res.RSSI = prev.RSSI
		}
	}
	a.results[res.Address] = res
	a.mu.Unlock()

	rssi := res.RSSI
	a.reportAvailability(res.Address, true, &rssi)

	if res.Name != "" || len(res.Services) > 0 {
		a.pushInbound(adapter.Inbound{
			Protocol: "ble",
			Address:  res.Address,
			Kind:     adapter.KindMeta,
			Data: map[string]any{
				"name":         res.Name,
				"services":     res.Services,
				"rssi":         res.RSSI,
				"address_type": res.AddressType,
			},
			TS: now,
		})
	}
}

// reportAvailability pushes an availability inbound.
func (a *Adapter) reportAvailability(addr string, online bool, rssi *int) {
	a.pushInbound(adapter.Inbound{
		Protocol: "ble",
		Address:  addr,
		Kind:     adapter.KindAvailability,
		Online:   &online,
		RSSI:     rssi,
		TS:       time.Now().UnixMilli(),
	})
	a.mu.Lock()
	a.reportedOnline[addr] = online
	a.mu.Unlock()
}

// pushInbound hands a normalized inbound message to the registry handler.
func (a *Adapter) pushInbound(in adapter.Inbound) {
	a.mu.RLock()
	h := a.handler
	a.mu.RUnlock()
	if h != nil {
		h(context.Background(), in)
	}
}

// publishStatus emits the current status on the bus.
func (a *Adapter) publishStatus() {
	a.publisherMu.Lock()
	p := a.publisher
	a.publisherMu.Unlock()
	if p == nil {
		return
	}
	st := a.Status()
	p(bus.Event{
		Type: bus.EvBleStatus,
		Data: map[string]any{"status": st},
	})
}
