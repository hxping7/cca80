package mqttbroker

import (
	"time"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/packets"
)

// brokerHook implements the mochi-mqtt Hook interface: authentication, ACL,
// client lifecycle events and inbound message capture. It embeds
// mochi.HookBase to inherit default no-op implementations of the remaining
// hook methods.
//
// Locking rule: hook methods only take svc.cmu (never svc.mu), so they can run
// while mochi's Server.Close() waits for client goroutines without deadlocking
// against Service.Status/Reconfigure.
type brokerHook struct {
	mochi.HookBase
	svc *Service
}

// hook identifiers provided by this hook.
const (
	hookAuth       = mochi.OnConnectAuthenticate
	hookACL        = mochi.OnACLCheck
	hookConnect    = mochi.OnConnect
	hookDisconnect = mochi.OnDisconnect
	hookSubscribed = mochi.OnSubscribed
	hookPublish    = mochi.OnPublish
	hookPublished  = mochi.OnPublished
)

// ID returns the hook identifier.
func (h *brokerHook) ID() string { return "cca80-mqtt" }

// Provides reports whether the hook implements the given hook point.
func (h *brokerHook) Provides(b byte) bool {
	switch b {
	case hookAuth, hookACL, hookConnect, hookDisconnect, hookSubscribed, hookPublish, hookPublished:
		return true
	}
	return false
}

// Init performs hook initialisation (no-op).
func (h *brokerHook) Init(config any) error { return nil }

// Stop performs hook teardown (no-op).
func (h *brokerHook) Stop() error { return nil }

// OnConnectAuthenticate resolves the account via the AuthFunc callback.
// Anonymous (empty username), unknown and disabled accounts are rejected.
// On success it registers the connection entry (keyed by ClientID, owned by
// this *mochi.Client so a later takeover cannot be clobbered) and emits the
// mqtt_client "connected" event. mochi calls OnConnect *before*
// OnConnectAuthenticate, so this hook is the correct place for both.
func (h *brokerHook) OnConnectAuthenticate(cl *mochi.Client, pk packets.Packet) bool {
	username := string(pk.Connect.Username)
	password := string(pk.Connect.Password)

	if h.svc.auth == nil || username == "" {
		return false
	}
	info, ok := h.svc.auth(username, password)
	if !ok {
		h.svc.logger.Warn("mqtt authentication rejected", "client_id", cl.ID, "username", username)
		return false
	}

	remote := cl.Net.Remote
	h.svc.cmu.Lock()
	h.svc.clients[cl.ID] = &clientEntry{
		client:      cl,
		info:        info,
		remote:      remote,
		connectedAt: time.Now().UnixMilli(),
	}
	h.svc.cmu.Unlock()
	h.svc.emitClientEvent("connected", cl.ID, info.Username, remote)
	return true
}

// lookupEntry returns the entry for cl only when cl is still the current
// owner of its ClientID.
func (h *brokerHook) lookupEntry(cl *mochi.Client) (clientEntry, bool) {
	h.svc.cmu.Lock()
	entry, ok := h.svc.clients[cl.ID]
	h.svc.cmu.Unlock()
	if !ok || entry == nil || entry.client != cl {
		return clientEntry{}, false
	}
	return *entry, true
}

// OnACLCheck enforces the §3.4 ACL for publishes (write=true) and
// subscriptions (write=false). It runs on every publish, subscribe and
// delivery (mochi calls it before delivering to each subscriber), so an
// in-place AuthInfo refresh via ApplyUserChange takes effect immediately.
func (h *brokerHook) OnACLCheck(cl *mochi.Client, topic string, write bool) bool {
	entry, ok := h.lookupEntry(cl)
	if !ok {
		return false
	}
	if !checkACL(entry.info, topic, write) {
		h.svc.logger.Debug("mqtt ACL denied", "client_id", cl.ID, "username", entry.info.Username, "topic", topic, "write", write)
		return false
	}
	return true
}

// OnConnect is a no-op: mochi invokes OnConnect before OnConnectAuthenticate,
// at which point no entry exists yet. The connected event is emitted from
// OnConnectAuthenticate instead.
func (h *brokerHook) OnConnect(cl *mochi.Client, _ packets.Packet) error { return nil }

// OnDisconnect removes the client and emits a disconnected bus event, but
// only when the disconnecting connection is still the owner of the ClientID.
// A connection that was taken over by a newer connection with the same
// ClientID must not delete the new connection's entry.
func (h *brokerHook) OnDisconnect(cl *mochi.Client, _ error, _ bool) {
	var (
		username string
		remote   string
		removed  bool
	)
	h.svc.cmu.Lock()
	if entry, ok := h.svc.clients[cl.ID]; ok && entry != nil && entry.client == cl {
		delete(h.svc.clients, cl.ID)
		username = entry.info.Username
		remote = entry.remote
		removed = true
	}
	h.svc.cmu.Unlock()
	if removed {
		h.svc.emitClientEvent("disconnected", cl.ID, username, remote)
	}
}

// OnSubscribed keeps subscription statistics consistent (subscriptions are
// read live from the broker in Status).
func (h *brokerHook) OnSubscribed(cl *mochi.Client, _ packets.Packet, _ []byte) {}

// OnPublish captures every live inbound publish (retained or not) exactly
// once. mochi does not persist retained messages across restarts (retention is
// in-memory), so there is no startup retained replay; the broker previously
// kept an inline "#" subscription for that purpose which double-ingested every
// live publish. Internal $SYS topics and the inline client are ignored.
func (h *brokerHook) OnPublish(cl *mochi.Client, pk packets.Packet) (packets.Packet, error) {
	if cl.Net.Inline {
		return pk, nil
	}
	if isInternalTopic(pk.TopicName) {
		return pk, nil
	}
	h.svc.ingest(pk.TopicName, pk.Payload)
	h.svc.statsRecv.Add(1)
	return pk, nil
}

// OnPublished counts messages published by non-inline clients (one per
// publish event, not per subscriber delivery).
func (h *brokerHook) OnPublished(cl *mochi.Client, _ packets.Packet) {
	if cl.Net.Inline {
		return
	}
	h.svc.statsSent.Add(1)
}
