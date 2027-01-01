// Package rules implements the automation/scene rule engine of firerouter-iot.
//
// The engine loads rules from Storage, subscribes to the bus, evaluates
// incoming events against threshold / state / event triggers, and schedules
// time-based triggers. Slow action execution is offloaded to goroutines; the
// event loop itself never blocks on command dispatch or notifications.
package rules

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"firerouter-iot/internal/bus"
	"firerouter-iot/internal/model"
)

// Storage persists rules and rule logs. Implemented by the gateway store.
type Storage interface {
	ListRules() ([]*model.Rule, error)
	GetRule(id string) (*model.Rule, error)
	SaveRule(r *model.Rule) error
	DeleteRule(id string) error
	AppendRuleLog(l *model.RuleLog) (int64, error)
	ListRuleLogs(ruleID string, limit int) ([]*model.RuleLog, error)
	PruneRuleLogs(beforeMS int64) (int64, error)
}

// Notifier is the subset of the notification interface the engine uses.
// *notify.Notifier satisfies it automatically.
type Notifier interface {
	SendChannel(ctx context.Context, channel string, msg model.Notification) ([]model.NotifyResult, error)
}

// triggerInfo describes the event that fired a rule, used for templates and
// device resolution.
type triggerInfo struct {
	DeviceID string
	Key      string
	Value    any
	Source   string // human readable trigger summary
}

// ruleRuntime holds per-rule transient evaluation state.
type ruleRuntime struct {
	mu sync.Mutex

	// threshold: armed=false means the rule has fired and must wait for the
	// hysteresis band to be left before re-arming.
	armed bool
	timer *time.Timer

	// state: previous condition result for edge detection.
	prev bool

	// schedule state.
	lastAtFire string    // date key "2006-01-02" for daily "at" rules.
	lastEvery  time.Time // last interval-schedule fire.

	// running serializes action execution for the same rule.
	running bool
}

func newRuntime() *ruleRuntime {
	return &ruleRuntime{armed: true}
}

// Engine evaluates rules against bus events and dispatches their actions.
type Engine struct {
	bus *bus.Bus
	st  Storage
	ctl model.DeviceController
	n   Notifier
	log *slog.Logger
	now func() time.Time

	mu sync.RWMutex
	// rules maps id -> rule; order lists ids sorted by CreatedAt.
	rules map[string]*model.Rule
	order []string

	rtMu sync.Mutex
	rt   map[string]*ruleRuntime

	cancel context.CancelFunc
	wg     sync.WaitGroup
	sub    *bus.Subscription
}

// New constructs an engine. The caller must call Start after construction.
func New(b *bus.Bus, st Storage, ctl model.DeviceController, n Notifier, logger *slog.Logger) *Engine {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Engine{
		bus:   b,
		st:    st,
		ctl:   ctl,
		n:     n,
		log:   logger,
		now:   time.Now,
		rules: make(map[string]*model.Rule),
		rt:    make(map[string]*ruleRuntime),
	}
}

// Start loads persisted rules, subscribes to the bus, and starts the event and
// scheduling loops. It is safe to call once.
func (e *Engine) Start(ctx context.Context) error {
	rules, err := e.st.ListRules()
	if err != nil {
		return fmt.Errorf("load rules: %w", err)
	}

	e.mu.Lock()
	e.rules = make(map[string]*model.Rule, len(rules))
	e.rtMu.Lock()
	e.rt = make(map[string]*ruleRuntime, len(rules))
	for _, r := range rules {
		e.rules[r.ID] = r
		e.rt[r.ID] = newRuntime()
	}
	e.rtMu.Unlock()
	e.reorderLocked()
	e.mu.Unlock()

	// Seed availability state for online/offline state rules so a restart does
	// not fire on devices that were already online.
	e.seedAvailability()

	e.sub = e.bus.Subscribe(256)
	runCtx, cancel := context.WithCancel(ctx)
	e.cancel = cancel

	e.wg.Add(1)
	go e.eventLoop(runCtx)
	e.wg.Add(1)
	go e.scheduleLoop(runCtx)
	return nil
}

// Stop cancels loops and waits for background goroutines to exit. Idempotent.
func (e *Engine) Stop() {
	if e.cancel != nil {
		e.cancel()
	}
	if e.sub != nil {
		e.sub.Close()
	}
	e.wg.Wait()
}

// seedAvailability initializes online/offline state rules from the registry.
func (e *Engine) seedAvailability() {
	if e.ctl == nil {
		return
	}
	devices := e.ctl.ListDevices()
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, r := range e.rules {
		if r.Trigger.Type != "state" || !isOnlineKey(r.Trigger.Key) {
			continue
		}
		rt := e.getRT(r.ID)
		rt.mu.Lock()
		for _, d := range devices {
			if r.Trigger.DeviceID == "" || r.Trigger.DeviceID == d.ID {
				rt.prev = expectOnline(r.Trigger) == d.Online
			}
		}
		rt.mu.Unlock()
	}
}

func (e *Engine) getRT(id string) *ruleRuntime {
	e.rtMu.Lock()
	defer e.rtMu.Unlock()
	rt, ok := e.rt[id]
	if !ok {
		rt = newRuntime()
		e.rt[id] = rt
	}
	return rt
}

func (e *Engine) eventLoop(ctx context.Context) {
	defer e.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-e.sub.C:
			if !ok {
				return
			}
			e.handleEvent(ctx, ev)
		}
	}
}

func (e *Engine) scheduleLoop(ctx context.Context) {
	defer e.wg.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.checkSchedules(ctx)
		}
	}
}

func (e *Engine) handleEvent(ctx context.Context, ev bus.Event) {
	switch ev.Type {
	case bus.EvTelemetry:
		e.evalTelemetry(ctx, ev)
	case bus.EvDeviceAvailability:
		e.evalAvailability(ctx, ev)
	case bus.EvDeviceEvent:
		e.evalDeviceEvent(ctx, ev)
	case bus.EvDeviceChanged:
		// A deleted device: cancel any pending timers bound to it.
		if action, _ := ev.Data["action"].(string); action == "deleted" {
			e.cleanupDevice(ev.DeviceID)
		}
	case bus.EvDeviceState:
		// Full state snapshots drive the UI; telemetry/availability events
		// below already drive rule evaluation.
	}
}

// snapshotRules returns deep copies of all rules under lock.
func (e *Engine) snapshotRules() []*model.Rule {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]*model.Rule, 0, len(e.order))
	for _, id := range e.order {
		out = append(out, cloneRule(e.rules[id]))
	}
	return out
}

func (e *Engine) evalTelemetry(ctx context.Context, ev bus.Event) {
	for _, rule := range e.snapshotRules() {
		if !rule.Enabled {
			continue
		}
		tr := rule.Trigger
		switch tr.Type {
		case "threshold":
			if tr.DeviceID == "" || tr.DeviceID != ev.DeviceID || tr.Key != ev.Key {
				continue
			}
			e.evalThreshold(ctx, rule, ev)
		case "state":
			if isOnlineKey(tr.Key) {
				continue
			}
			if tr.DeviceID == "" || tr.DeviceID != ev.DeviceID || tr.Key != ev.Key {
				continue
			}
			e.evalStateProp(ctx, rule, ev)
		}
	}
}

func (e *Engine) evalThreshold(ctx context.Context, rule *model.Rule, ev bus.Event) {
	v, ok := toFloat(ev.Value)
	if !ok {
		return
	}
	thr, ok := toFloat(rule.Trigger.Value)
	if !ok {
		return
	}
	satisfied := compare(v, thr, rule.Trigger.Op)

	rt := e.getRT(rule.ID)
	rt.mu.Lock()
	needFire := false
	if satisfied {
		if rt.armed {
			if rule.Trigger.ForSec > 0 {
				if rt.timer == nil {
					d := time.Duration(rule.Trigger.ForSec) * time.Second
					rt.timer = time.AfterFunc(d, func() { e.onThresholdTimer(rule.ID) })
				}
			} else {
				rt.armed = false
				needFire = true
			}
		}
	} else {
		if rt.timer != nil {
			rt.timer.Stop()
			rt.timer = nil
		}
		if shouldReArm(rule.Trigger, v, thr) {
			rt.armed = true
		}
	}
	rt.mu.Unlock()

	if needFire {
		e.requestFire(ctx, rule, triggerInfo{DeviceID: ev.DeviceID, Key: ev.Key, Value: ev.Value, Source: "threshold"})
	}
}

// shouldReArm reports whether the value has left the hysteresis band after a
// fire, allowing the threshold to arm again.
func shouldReArm(tr model.Trigger, v, thr float64) bool {
	switch tr.Op {
	case ">", ">=":
		return v < thr-tr.Hysteresis
	case "<", "<=":
		return v > thr+tr.Hysteresis
	default:
		// == / !=: no meaningful hysteresis; re-arm once unsatisfied.
		return true
	}
}

// onThresholdTimer fires when a for_sec duration has elapsed; it re-checks the
// condition against the latest cached telemetry before acting.
func (e *Engine) onThresholdTimer(ruleID string) {
	rule, ok := e.Get(ruleID)
	if !ok || !rule.Enabled {
		return
	}
	dev, ok := e.ctl.GetDevice(rule.Trigger.DeviceID)
	if !ok {
		return
	}
	ps, exists := dev.State[rule.Trigger.Key]
	if !exists {
		return
	}
	v, vok := toFloat(ps.Value)
	thr, thok := toFloat(rule.Trigger.Value)
	if !vok || !thok || !compare(v, thr, rule.Trigger.Op) {
		return
	}
	rt := e.getRT(ruleID)
	rt.mu.Lock()
	rt.timer = nil
	rt.armed = false
	rt.mu.Unlock()

	e.requestFire(context.Background(), rule, triggerInfo{
		DeviceID: rule.Trigger.DeviceID,
		Key:      rule.Trigger.Key,
		Value:    ps.Value,
		Source:   "threshold(for_sec)",
	})
}

func (e *Engine) evalStateProp(ctx context.Context, rule *model.Rule, ev bus.Event) {
	op := rule.Trigger.Op
	if op == "" {
		op = "=="
	}
	satisfied := propCompare(ev.Value, rule.Trigger.Value, op)

	rt := e.getRT(rule.ID)
	rt.mu.Lock()
	prev := rt.prev
	rt.prev = satisfied
	rt.mu.Unlock()

	if satisfied && !prev {
		e.requestFire(ctx, rule, triggerInfo{DeviceID: ev.DeviceID, Key: ev.Key, Value: ev.Value, Source: "state"})
	}
}

func (e *Engine) evalAvailability(ctx context.Context, ev bus.Event) {
	online := extractOnline(ev)
	for _, rule := range e.snapshotRules() {
		if !rule.Enabled || rule.Trigger.Type != "state" || !isOnlineKey(rule.Trigger.Key) {
			continue
		}
		if rule.Trigger.DeviceID != "" && rule.Trigger.DeviceID != ev.DeviceID {
			continue
		}
		cur := expectOnline(rule.Trigger) == online
		rt := e.getRT(rule.ID)
		rt.mu.Lock()
		prev := rt.prev
		rt.prev = cur
		rt.mu.Unlock()
		if cur && !prev {
			e.requestFire(ctx, rule, triggerInfo{DeviceID: ev.DeviceID, Key: rule.Trigger.Key, Value: online, Source: "state"})
		}
	}
}

func extractOnline(ev bus.Event) bool {
	if v, ok := ev.Data["online"]; ok {
		return truthy(v)
	}
	return truthy(ev.Value)
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "1" || s == "true" || s == "online" || s == "on"
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	}
	return false
}

func (e *Engine) evalDeviceEvent(ctx context.Context, ev bus.Event) {
	name, _ := ev.Data["name"].(string)
	for _, rule := range e.snapshotRules() {
		if !rule.Enabled || rule.Trigger.Type != "event" {
			continue
		}
		tr := rule.Trigger
		if tr.Key != "" && tr.Key != name {
			continue
		}
		if tr.DeviceID != "" && tr.DeviceID != ev.DeviceID {
			continue
		}
		if tr.Value != nil {
			data, _ := ev.Data["data"].(map[string]any)
			if data != nil {
				if dv, ok := data["value"]; ok && !looseEqual(dv, tr.Value) {
					continue
				}
			}
		}
		e.requestFire(ctx, rule, triggerInfo{DeviceID: ev.DeviceID, Key: name, Value: nil, Source: "event:" + name})
	}
}

func (e *Engine) cleanupDevice(deviceID string) {
	if deviceID == "" {
		return
	}
	e.rtMu.Lock()
	for _, rt := range e.rt {
		rt.mu.Lock()
		if rt.timer != nil {
			rt.timer.Stop()
			rt.timer = nil
		}
		rt.mu.Unlock()
	}
	e.rtMu.Unlock()
}

func (e *Engine) checkSchedules(ctx context.Context) {
	now := e.now()
	for _, rule := range e.snapshotRules() {
		if !rule.Enabled {
			continue
		}
		tr := rule.Trigger
		switch {
		case tr.EverySec > 0:
			rt := e.getRT(rule.ID)
			rt.mu.Lock()
			last := rt.lastEvery
			rt.mu.Unlock()
			if last.IsZero() || now.Sub(last) >= time.Duration(tr.EverySec)*time.Second {
				rt.mu.Lock()
				rt.lastEvery = now
				rt.mu.Unlock()
				e.requestFire(ctx, rule, triggerInfo{Source: "schedule"})
			}
		case tr.At != "":
			h, m, ok := parseHHMM(tr.At)
			if !ok || !dayMatches(tr.Days, now) {
				continue
			}
			if now.Hour() != h || now.Minute() != m {
				continue
			}
			dayKey := now.Format("2006-01-02")
			rt := e.getRT(rule.ID)
			rt.mu.Lock()
			fired := rt.lastAtFire == dayKey
			rt.mu.Unlock()
			if !fired {
				rt.mu.Lock()
				rt.lastAtFire = dayKey
				rt.mu.Unlock()
				e.requestFire(ctx, rule, triggerInfo{Source: "schedule:" + tr.At})
			}
		}
	}
}

// requestFire evaluates cooldown and the running lock, then offloads execution
// to a goroutine. It never blocks the event loop.
func (e *Engine) requestFire(ctx context.Context, rule *model.Rule, info triggerInfo) {
	rt := e.getRT(rule.ID)
	rt.mu.Lock()
	if rt.running {
		rt.mu.Unlock()
		return
	}
	if rule.CooldownSec > 0 && rule.LastTriggeredAt > 0 {
		now := e.now().UnixMilli()
		if now-rule.LastTriggeredAt < int64(rule.CooldownSec)*1000 {
			rt.mu.Unlock()
			// Cooldown skip: no action, no skipped log (avoids log storm);
			// LastTriggeredAt is left untouched.
			return
		}
	}
	rt.running = true
	rt.mu.Unlock()

	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer func() {
			rt.mu.Lock()
			rt.running = false
			rt.mu.Unlock()
		}()
		e.executeRule(ctx, rule, info, true)
	}()
}

// executeRule runs the action sequence, records a RuleLog, persists it and
// publishes bus events. recordLast=false (RunNow) leaves LastTriggeredAt alone.
func (e *Engine) executeRule(ctx context.Context, rule *model.Rule, info triggerInfo, recordLast bool) *model.RuleLog {
	now := e.now()
	log := &model.RuleLog{
		RuleID:   rule.ID,
		RuleName: rule.Name,
		TS:       now.UnixMilli(),
		Trigger:  info.Source,
	}
	start := now

	// Re-read the freshest rule snapshot so concurrent edits are honored.
	if fresh, ok := e.Get(rule.ID); ok {
		rule = fresh
	}

	var okCount, failCount int
	stopRemaining := false

	for i := range rule.Actions {
		if stopRemaining {
			break
		}
		act := rule.Actions[i]
		step := model.ActionStep{Type: act.Type, TS: now.UnixMilli()}

		switch act.Type {
		case "device_command":
			target := act.DeviceID
			if target == "" {
				target = info.DeviceID
			}
			step.Target = target
			if target == "" {
				step.OK = false
				step.Detail = "no device"
			} else {
				params := cloneParams(act.Params)
				renderParams(params, rule.Name, info, e.ctl, now)
				res, err := e.ctl.ExecuteCommand(ctx, target, act.Command, params, "rule:"+rule.ID)
				switch {
				case err != nil:
					step.OK = false
					step.Detail = err.Error()
				case res == nil:
					step.OK = false
					step.Detail = "nil result"
				case !res.OK:
					step.OK = false
					step.Detail = res.Message
				default:
					step.OK = true
				}
			}
		case "notify":
			title := renderTemplate(act.Title, rule.Name, info, e.ctl, now)
			message := renderTemplate(act.Message, rule.Name, info, e.ctl, now)
			res, err := e.n.SendChannel(ctx, act.Channel, model.Notification{
				Title:   title,
				Message: message,
				RuleID:  rule.ID,
				TS:      now.UnixMilli(),
			})
			switch {
			case err != nil:
				step.OK = false
				step.Detail = err.Error()
			default:
				allOK := true
				for _, r := range res {
					if !r.OK {
						allOK = false
						if r.Detail != "" {
							step.Detail += r.Channel + ": " + r.Detail + " "
						}
					}
				}
				step.OK = allOK
			}
		case "delay":
			sec := act.DelaySec
			if sec < 1 {
				sec = 1
			}
			select {
			case <-ctx.Done():
				step.OK = false
				step.Detail = "context canceled"
				stopRemaining = true
			case <-time.After(time.Duration(sec) * time.Second):
				step.OK = true
			}
		default:
			step.OK = false
			step.Detail = "unknown action type"
		}

		if step.OK {
			okCount++
		} else {
			failCount++
		}
		log.Steps = append(log.Steps, step)
	}

	switch {
	case failCount == 0:
		log.Status = "success"
	case okCount == 0:
		log.Status = "failed"
	default:
		log.Status = "partial"
	}
	log.DurationMS = e.now().Sub(start).Milliseconds()

	if id, err := e.st.AppendRuleLog(log); err != nil {
		e.log.Warn("append rule log failed", "rule_id", rule.ID, "err", err)
	} else {
		log.ID = id
	}
	e.publishRuleLog(rule, log)

	if recordLast {
		rule.LastTriggeredAt = log.TS
		if err := e.st.SaveRule(rule); err != nil {
			e.log.Warn("persist rule last_triggered_at failed", "rule_id", rule.ID, "err", err)
		}
		e.mu.Lock()
		if cur, ok := e.rules[rule.ID]; ok {
			cur.LastTriggeredAt = log.TS
		}
		e.mu.Unlock()
	}
	return log
}

// renderParams substitutes templates inside string param values.
func renderParams(params map[string]any, ruleName string, info triggerInfo, ctl model.DeviceController, now time.Time) {
	for k, v := range params {
		if s, ok := v.(string); ok {
			params[k] = renderTemplate(s, ruleName, info, ctl, now)
		}
	}
}

func (e *Engine) publishRuleLog(rule *model.Rule, log *model.RuleLog) {
	e.bus.Publish(bus.Event{
		Type:     bus.EvRuleTriggered,
		DeviceID: rule.ID,
		Data: map[string]any{
			"rule_id":   rule.ID,
			"rule_name": rule.Name,
			"log":       log,
		},
	})
	e.bus.Publish(bus.Event{
		Type: bus.EvRuleLog,
		Data: logToMap(log),
	})
}

func logToMap(l *model.RuleLog) map[string]any {
	b, _ := json.Marshal(l)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

// ---------- CRUD ----------

// List returns copies of all rules, sorted by CreatedAt.
func (e *Engine) List() []*model.Rule {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]*model.Rule, 0, len(e.order))
	for _, id := range e.order {
		out = append(out, cloneRule(e.rules[id]))
	}
	return out
}

// Get returns a copy of one rule.
func (e *Engine) Get(id string) (*model.Rule, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	r, ok := e.rules[id]
	if !ok {
		return nil, false
	}
	return cloneRule(r), true
}

// Create validates, assigns an id and timestamps, persists and activates the rule.
func (e *Engine) Create(r *model.Rule) (*model.Rule, error) {
	if err := ValidateRule(r); err != nil {
		return nil, err
	}
	cp := cloneRule(r)
	if cp.ID == "" {
		buf := make([]byte, 4)
		if _, err := rand.Read(buf); err != nil {
			return nil, fmt.Errorf("generate id: %w", err)
		}
		cp.ID = "rule-" + hex.EncodeToString(buf)
	}
	now := e.now().UnixMilli()
	cp.CreatedAt = now
	cp.UpdatedAt = now
	cp.LastTriggeredAt = 0

	if err := e.st.SaveRule(cp); err != nil {
		return nil, err
	}

	e.mu.Lock()
	e.rules[cp.ID] = cp
	e.rtMu.Lock()
	e.rt[cp.ID] = newRuntime()
	e.rtMu.Unlock()
	e.reorderLocked()
	e.mu.Unlock()
	return cloneRule(cp), nil
}

// Update replaces a rule. In-flight timers, hysteresis and edge state are reset.
func (e *Engine) Update(id string, r *model.Rule) (*model.Rule, error) {
	e.mu.RLock()
	old, ok := e.rules[id]
	e.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("rule_not_found")
	}
	if err := ValidateRule(r); err != nil {
		return nil, err
	}
	cp := cloneRule(r)
	cp.ID = id
	cp.CreatedAt = old.CreatedAt
	cp.LastTriggeredAt = old.LastTriggeredAt
	cp.UpdatedAt = e.now().UnixMilli()

	if err := e.st.SaveRule(cp); err != nil {
		return nil, err
	}

	e.mu.Lock()
	e.rules[id] = cp
	e.mu.Unlock()
	e.rtMu.Lock()
	if rt, ok := e.rt[id]; ok && rt.timer != nil {
		rt.timer.Stop()
	}
	e.rt[id] = newRuntime()
	e.rtMu.Unlock()
	return cloneRule(cp), nil
}

// Delete removes a rule and its runtime state.
func (e *Engine) Delete(id string) error {
	e.mu.RLock()
	_, ok := e.rules[id]
	e.mu.RUnlock()
	if !ok {
		return fmt.Errorf("rule_not_found")
	}
	if err := e.st.DeleteRule(id); err != nil {
		return err
	}
	e.mu.Lock()
	delete(e.rules, id)
	e.reorderLocked()
	e.mu.Unlock()
	e.rtMu.Lock()
	if rt, ok := e.rt[id]; ok && rt.timer != nil {
		rt.timer.Stop()
	}
	delete(e.rt, id)
	e.rtMu.Unlock()
	return nil
}

// RunNow executes a rule immediately, ignoring Enabled and cooldown. It does
// not update LastTriggeredAt (so it does not affect cooldown).
func (e *Engine) RunNow(ctx context.Context, id string) (*model.RuleLog, error) {
	rule, ok := e.Get(id)
	if !ok {
		return nil, fmt.Errorf("rule_not_found")
	}
	rt := e.getRT(id)
	rt.mu.Lock()
	if rt.running {
		rt.mu.Unlock()
		return nil, errors.New("rule already running")
	}
	rt.running = true
	rt.mu.Unlock()
	defer func() {
		rt.mu.Lock()
		rt.running = false
		rt.mu.Unlock()
	}()

	log := e.executeRule(ctx, rule, triggerInfo{Source: "manual"}, false)
	return log, nil
}

// Logs returns rule logs; ruleID="" returns all logs.
func (e *Engine) Logs(ruleID string, limit int) ([]*model.RuleLog, error) {
	if limit <= 0 {
		limit = 50
	}
	return e.st.ListRuleLogs(ruleID, limit)
}

// reorderLocked sorts order by CreatedAt ascending (oldest first).
func (e *Engine) reorderLocked() {
	e.order = e.order[:0]
	for id := range e.rules {
		e.order = append(e.order, id)
	}
	sort.Slice(e.order, func(i, j int) bool {
		return e.rules[e.order[i]].CreatedAt < e.rules[e.order[j]].CreatedAt
	})
}
