package mqttbroker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"firerouter-iot/internal/adapter"
	"firerouter-iot/internal/bus"
	"firerouter-iot/internal/model"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"
)

// ErrUnsupportedCommand is returned when the device/style does not support the
// requested command. The API maps it to HTTP 400 "unsupported_command".
var ErrUnsupportedCommand = errors.New("unsupported command")

// ErrInvalidParams is returned when command parameters are missing or invalid.
// The API maps it to HTTP 400 "invalid_params".
var ErrInvalidParams = errors.New("invalid params")

// AuthInfo is the resolved identity/ACL of a connected MQTT account.
type AuthInfo struct {
	Username      string
	Role          string
	DeviceID      string
	DeviceAddress string
	Topics        []string
}

// AuthFunc authenticates a connecting client. An empty username must return
// false (anonymous connections are rejected).
type AuthFunc func(username, password string) (AuthInfo, bool)

// Config is the runtime MQTT broker configuration.
type Config struct {
	Bind    string
	Port    int
	Enabled bool
}

// ClientInfo describes one connected client for /api/mqtt/status.
type ClientInfo struct {
	ClientID      string   `json:"client_id"`
	Username      string   `json:"username"`
	Remote        string   `json:"remote"`
	ConnectedAt   int64    `json:"connected_at"`
	Subscriptions []string `json:"subscriptions,omitempty"`
}

// Stats is the broker traffic statistics.
type Stats struct {
	Clients       int   `json:"clients"`
	Subscriptions int   `json:"subscriptions"`
	MsgsReceived  int64 `json:"msgs_received"`
	MsgsSent      int64 `json:"msgs_sent"`
	MsgsDropped   int64 `json:"msgs_dropped"`
}

// Status is the broker status reported by /api/mqtt/status.
type Status struct {
	Enabled bool         `json:"enabled"`
	Running bool         `json:"running"`
	Bind    string       `json:"bind"`
	Port    int          `json:"port"`
	Clients []ClientInfo `json:"clients"`
	Stats   Stats        `json:"stats"`
	Error   string       `json:"error,omitempty"`
}

// clientEntry is the gateway-side record of one authenticated connection.
// client identifies the owning *mochi.Client so a stale connection's
// OnDisconnect cannot remove a newer connection with the same ClientID
// (MQTT-3.1.4-2 session takeover).
type clientEntry struct {
	client      *mochi.Client
	info        AuthInfo
	remote      string
	connectedAt int64
}

type inboundMsg struct {
	topic   string
	payload []byte
}

// Service embeds the mochi-mqtt broker and acts as the MQTT adapter: it
// authenticates clients, enforces the §3.4 ACL, normalises inbound messages
// into adapter.Inbound and publishes outbound commands.
type Service struct {
	// opMu serialises lifecycle operations (Start/Stop/Reconfigure).
	opMu sync.Mutex
	// mu guards cfg/server/hook/running/lastErr/workerCancel/workerDone only.
	// It is never held while calling into the mochi server (which may invoke
	// hooks that take cmu). This avoids the lock-order inversion where a hook
	// blocks on s.mu while Server.Close waits for the hook to return.
	mu sync.Mutex
	// cmu guards the clients map. Hooks only take cmu, never mu.
	cmu sync.Mutex

	cfg          Config
	auth         AuthFunc
	handler      adapter.InboundHandler
	publishEvent func(bus.Event)
	logger       *slog.Logger

	server       *mochi.Server
	hook         *brokerHook
	clients      map[string]*clientEntry
	statsRecv    atomic.Int64
	statsSent    atomic.Int64
	statsDrop    atomic.Int64
	inbound      chan inboundMsg
	workerCancel context.CancelFunc
	workerDone   chan struct{}
	running      bool
	lastErr      string
}

// New constructs the MQTT broker service. The broker is not started until
// Start is called.
func New(cfg Config, auth AuthFunc, handler adapter.InboundHandler, publishEvent func(bus.Event), logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		cfg:          cfg,
		auth:         auth,
		handler:      handler,
		publishEvent: publishEvent,
		logger:       logger,
		clients:      map[string]*clientEntry{},
		inbound:      make(chan inboundMsg, 256),
	}
}

// Name returns the adapter protocol name.
func (s *Service) Name() string { return "mqtt" }

// Start starts the TCP listener. It is non-blocking: on listen failure it
// records Status.Error and returns the error. A disabled broker returns nil
// without listening. The worker lifetime is bound to ctx; callers that pass a
// long-lived signal context get a worker that exits on shutdown, while
// Reconfigure derives the worker from the broker lifecycle (background) so an
// HTTP request context can never kill ingestion.
func (s *Service) Start(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	s.mu.Lock()
	cfg := s.cfg
	running := s.running
	s.mu.Unlock()

	if !cfg.Enabled {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
		return nil
	}
	if running {
		return nil
	}
	return s.start(ctx, cfg)
}

func (s *Service) start(ctx context.Context, cfg Config) error {
	opts := &mochi.Options{InlineClient: true, Logger: s.logger}
	srv := mochi.New(opts)

	hook := &brokerHook{svc: s}
	if err := srv.AddHook(hook, nil); err != nil {
		s.recordErr(err)
		return err
	}

	address := fmt.Sprintf("%s:%d", cfg.Bind, cfg.Port)
	ln := listeners.NewTCP(listeners.Config{ID: "cca80-mqtt", Address: address})
	if err := srv.AddListener(ln); err != nil {
		s.recordErr(err)
		return err
	}
	if err := srv.Serve(); err != nil {
		_ = srv.Close()
		s.recordErr(err)
		return err
	}

	if ctx == nil {
		ctx = context.Background()
	}
	wctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})

	s.mu.Lock()
	s.hook = hook
	s.server = srv
	s.running = true
	s.lastErr = ""
	s.workerCancel = cancel
	s.workerDone = done
	s.mu.Unlock()

	go func() {
		defer close(done)
		s.worker(wctx)
	}()

	s.logger.Info("mqtt broker listening", "bind", cfg.Bind, "port", cfg.Port)
	return nil
}

func (s *Service) recordErr(err error) {
	s.mu.Lock()
	if err != nil {
		s.lastErr = err.Error()
	}
	s.mu.Unlock()
}

// Stop releases the listener and all connected clients.
func (s *Service) Stop(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	s.mu.Lock()
	srv, cancel, done := s.detachLocked()
	s.mu.Unlock()

	s.teardown(srv, cancel, done)
	return nil
}

// detachLocked clears the running state and returns the resources to tear
// down outside s.mu. Caller must hold s.mu.
func (s *Service) detachLocked() (*mochi.Server, context.CancelFunc, chan struct{}) {
	srv := s.server
	cancel := s.workerCancel
	done := s.workerDone
	s.hook = nil
	s.server = nil
	s.workerCancel = nil
	s.workerDone = nil
	s.running = false
	return srv, cancel, done
}

// teardown stops the worker (waiting for the in-flight message), drains stale
// queued messages and closes the mochi server. It must be called without
// holding s.mu or s.cmu.
func (s *Service) teardown(srv *mochi.Server, cancel context.CancelFunc, done chan struct{}) {
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			s.logger.Warn("mqtt worker did not exit within 3s")
		}
	}
	// Drop messages queued before the stop so a later restart never replays
	// stale traffic.
	s.drainInbound()
	if srv != nil {
		_ = srv.Close()
	}
	s.cmu.Lock()
	s.clients = map[string]*clientEntry{}
	s.cmu.Unlock()
}

// Reconfigure stops the old listener and restarts with the new configuration.
// On failure the previous state is torn down, Status.Error retains the cause
// and the error is returned.
func (s *Service) Reconfigure(ctx context.Context, cfg Config) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	s.mu.Lock()
	srv, cancel, done := s.detachLocked()
	s.cfg = cfg
	s.lastErr = ""
	s.mu.Unlock()

	s.teardown(srv, cancel, done)
	if !cfg.Enabled {
		return nil
	}
	return s.start(ctx, cfg)
}

// Status returns the current broker status, client list and statistics.
// It snapshots the service state under s.mu and releases the lock before
// querying the mochi server, so hook goroutines never contend with Status in
// the opposite lock order.
func (s *Service) Status() Status {
	s.mu.Lock()
	cfg := s.cfg
	running := s.running
	lastErr := s.lastErr
	srv := s.server
	s.mu.Unlock()

	st := Status{
		Enabled: cfg.Enabled,
		Running: running,
		Bind:    cfg.Bind,
		Port:    cfg.Port,
		Clients: make([]ClientInfo, 0),
		Error:   lastErr,
	}
	st.Stats.MsgsReceived = s.statsRecv.Load()
	st.Stats.MsgsSent = s.statsSent.Load()
	st.Stats.MsgsDropped = s.statsDrop.Load()

	if srv != nil {
		// Snapshot the gateway-side entries; values are copied so no lock is
		// held while walking the broker's client table.
		s.cmu.Lock()
		entries := make(map[string]clientEntry, len(s.clients))
		for id, e := range s.clients {
			if e != nil {
				entries[id] = *e
			}
		}
		s.cmu.Unlock()

		for id, cl := range srv.Clients.GetAll() {
			if cl == nil || cl.Net.Inline {
				continue
			}
			info := AuthInfo{}
			remote := cl.Net.Remote
			connectedAt := int64(0)
			if e, ok := entries[id]; ok && e.client == cl {
				info = e.info
				remote = e.remote
				connectedAt = e.connectedAt
			}
			subs := make([]string, 0)
			for _, sub := range cl.State.Subscriptions.GetAll() {
				subs = append(subs, sub.Filter)
			}
			st.Clients = append(st.Clients, ClientInfo{
				ClientID:      id,
				Username:      info.Username,
				Remote:        remote,
				ConnectedAt:   connectedAt,
				Subscriptions: subs,
			})
		}
	}
	st.Stats.Clients = len(st.Clients)
	subs := 0
	for _, c := range st.Clients {
		subs += len(c.Subscriptions)
	}
	st.Stats.Subscriptions = subs
	return st
}

// Discover returns recently seen but unregistered namespaces. The MQTT
// adapter currently reports an empty list; registry auto-registration handles
// new devices from inbound messages.
func (s *Service) Discover(ctx context.Context) ([]adapter.DeviceCandidate, error) {
	return nil, nil
}

// Command publishes a mapped command to a device. It returns
// *adapter.ErrUnavailable when the broker is stopped, ErrUnsupportedCommand
// or ErrInvalidParams when the command cannot be mapped. The context is
// honoured at the dispatch boundary (cancellation or deadline stops further
// publishes); mochi's inline Publish itself is a synchronous in-process call
// that does not accept a context.
func (s *Service) Command(ctx context.Context, dev *model.Device, cmd adapter.Command) error {
	s.mu.Lock()
	srv := s.server
	running := s.running
	s.mu.Unlock()

	if !running || srv == nil {
		return &adapter.ErrUnavailable{Protocol: "mqtt", Reason: "broker stopped"}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	plan, err := buildCommand(dev, cmd)
	if err != nil {
		return err
	}

	for i, topic := range plan.topics {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := srv.Publish(topic, plan.payloads[i], false, 1); err != nil {
			s.logger.Warn("mqtt command publish failed", "topic", topic, "error", err)
			return err
		}
	}
	return nil
}

// ApplyUserChange applies an MQTT account update (or disable/delete when
// !u.Enabled) to connections that are already online. Connections of the
// account get their AuthInfo refreshed in place so the next publish or
// subscription delivery is checked against the new ACL without forcing a
// reconnect (CONTRACT §3.4: 已连接客户端不强制断开，新 ACL 立即生效). When the
// account is disabled or deleted, all of its connections are disconnected.
// It returns the number of connections that were disconnected.
func (s *Service) ApplyUserChange(u model.MQTTUser, deviceAddress string) int {
	var toDrop []*mochi.Client
	newInfo := AuthInfo{
		Username:      u.Username,
		Role:          u.Role,
		DeviceID:      u.DeviceID,
		DeviceAddress: deviceAddrFor(u, deviceAddress),
		Topics:        append([]string(nil), u.Topics...),
	}

	s.cmu.Lock()
	for _, e := range s.clients {
		if e == nil || e.info.Username == "" || e.info.Username != u.Username {
			continue
		}
		if !u.Enabled {
			if e.client != nil {
				toDrop = append(toDrop, e.client)
			}
			continue
		}
		e.info = newInfo
	}
	s.cmu.Unlock()

	if len(toDrop) == 0 {
		return 0
	}
	s.mu.Lock()
	srv := s.server
	s.mu.Unlock()

	dropped := 0
	for _, cl := range toDrop {
		if srv != nil {
			// Sends an MQTT5 DISCONNECT (administrative action) and stops the
			// client; the read loop then emits OnDisconnect, which removes the
			// entry and publishes the mqtt_client disconnected event.
			_ = srv.DisconnectClient(cl, packets.ErrAdministrativeAction)
		}
		dropped++
	}
	return dropped
}

func deviceAddrFor(u model.MQTTUser, deviceAddress string) string {
	if u.Role != "device" {
		return ""
	}
	if a := strings.TrimSpace(deviceAddress); a != "" {
		return a
	}
	return u.DeviceID
}

// ---------- inbound ingestion ----------

// ingest queues a raw inbound message for asynchronous normalisation. It
// never blocks the broker; overflow is counted as dropped.
func (s *Service) ingest(topic string, payload []byte) {
	p := make([]byte, len(payload))
	copy(p, payload)
	select {
	case s.inbound <- inboundMsg{topic: topic, payload: p}:
	default:
		s.statsDrop.Add(1)
		s.logger.Warn("mqtt inbound queue full, message dropped", "topic", topic)
	}
}

// drainInbound discards messages left in the inbound queue.
func (s *Service) drainInbound() {
	for {
		select {
		case <-s.inbound:
		default:
			return
		}
	}
}

func (s *Service) worker(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case msg := <-s.inbound:
			if ctx.Err() != nil {
				return
			}
			s.handleInbound(msg)
		}
	}
}

func (s *Service) handleInbound(msg inboundMsg) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("mqtt inbound panic recovered", "topic", msg.topic, "err", r)
		}
	}()
	if s.handler == nil {
		return
	}
	for _, in := range ParseInbound(msg.topic, msg.payload) {
		s.handler(context.Background(), in)
	}
}

// emitClientEvent publishes an mqtt_client bus event when a callback is set.
func (s *Service) emitClientEvent(action, clientID, username, remote string) {
	if s.publishEvent == nil {
		return
	}
	s.publishEvent(bus.Event{
		Type: bus.EvMqttClient,
		Data: map[string]any{
			"action":    action,
			"client_id": clientID,
			"username":  username,
			"remote":    remote,
		},
		TS: time.Now().UnixMilli(),
	})
}

// isInternalTopic reports whether a topic is broker-internal and must not be
// ingested as device traffic.
func isInternalTopic(topic string) bool {
	return strings.HasPrefix(topic, "$SYS/")
}
