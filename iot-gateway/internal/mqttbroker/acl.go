package mqttbroker

import (
	"errors"
	"strings"
)

// ErrInvalidTopics is returned by ValidateTopics when an MQTT account
// requests an extra topic outside its allowed namespace or with an invalid
// MQTT filter. The API maps it to HTTP 400 "invalid_topics".
var ErrInvalidTopics = errors.New("invalid mqtt topics")

const (
	// maxExtraTopics bounds the number of extra read filters per account.
	maxExtraTopics = 16
	// maxSegmentLen bounds a single topic segment (device address/key).
	maxSegmentLen = 128
	// maxTopicLen bounds a full topic name or filter.
	maxTopicLen = 512
)

// validSegment reports whether seg is a safe concrete MQTT topic segment: no
// wildcards ('+', '#'), no separator ('/'), no '$' (system topic prefix), no
// control characters and no whitespace.
func validSegment(seg string) bool {
	if seg == "" || len(seg) > maxSegmentLen {
		return false
	}
	for _, r := range seg {
		if r <= 0x20 || r == 0x7f || r == '/' || r == '+' || r == '#' || r == '$' {
			return false
		}
	}
	return true
}

// validPublishTopicName reports whether topic is a safe concrete MQTT topic
// name for publishing (no wildcards, no empty segments, not under '$').
func validPublishTopicName(topic string) bool {
	if topic == "" || len(topic) > maxTopicLen {
		return false
	}
	if strings.HasPrefix(topic, "/") || strings.HasSuffix(topic, "/") || strings.Contains(topic, "//") || strings.HasPrefix(topic, "$") {
		return false
	}
	for _, seg := range strings.Split(topic, "/") {
		if !validSegment(seg) {
			return false
		}
	}
	return true
}

// validTopicFilter reports whether filter is a syntactically valid MQTT
// subscription filter and not a $ system topic filter: '#' may only appear as
// the last segment, '+' only as a whole segment, no empty segments.
func validTopicFilter(filter string) bool {
	if filter == "" || len(filter) > maxTopicLen {
		return false
	}
	if strings.HasPrefix(filter, "$") || strings.HasPrefix(filter, "/") || strings.HasSuffix(filter, "/") || strings.Contains(filter, "//") {
		return false
	}
	segs := strings.Split(filter, "/")
	for i, seg := range segs {
		switch {
		case seg == "#":
			if i != len(segs)-1 {
				return false
			}
		case seg == "+":
			// single-level wildcard is allowed anywhere.
		case strings.ContainsAny(seg, "+#"):
			return false
		case !validSegment(seg):
			return false
		}
	}
	return true
}

// ValidateTopics validates and normalises the per-account extra read topics
// per CONTRACT §3.4:
//   - only role=device may carry extra topics;
//   - every filter must be a valid MQTT filter under cca80/<device_id>/... or
//     cca80/<device_address>/... (no '#' at the namespace root, no '$SYS');
//   - entries are trimmed, empty entries rejected, duplicates removed and the
//     list capped at maxExtraTopics.
func ValidateTopics(role, deviceID, deviceAddress string, topics []string) ([]string, error) {
	out := make([]string, 0, len(topics))
	if role != "device" {
		for _, raw := range topics {
			if strings.TrimSpace(raw) != "" {
				return nil, ErrInvalidTopics
			}
		}
		return out, nil
	}
	id := strings.TrimSpace(deviceID)
	addr := strings.TrimSpace(deviceAddress)
	if addr == "" {
		addr = id
	}
	if id == "" {
		if len(topics) > 0 {
			return nil, ErrInvalidTopics
		}
		return out, nil
	}
	allowed := []string{"cca80/" + id}
	if addr != "" && addr != id {
		allowed = append(allowed, "cca80/"+addr)
	}

	seen := make(map[string]bool, len(topics))
	for _, raw := range topics {
		f := strings.TrimSpace(raw)
		if !validTopicFilter(f) {
			return nil, ErrInvalidTopics
		}
		under := false
		for _, p := range allowed {
			if strings.HasPrefix(f, p+"/") {
				under = true
				break
			}
		}
		if !under {
			return nil, ErrInvalidTopics
		}
		if seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
		if len(out) > maxExtraTopics {
			return nil, ErrInvalidTopics
		}
	}
	return out, nil
}

// allowedDevicePrefixes returns the concrete cca80 namespace prefixes a
// device account may read/write. DeviceAddress falls back to DeviceID when
// empty.
func allowedDevicePrefixes(info AuthInfo) []string {
	id := info.DeviceID
	addr := info.DeviceAddress
	if addr == "" {
		addr = id
	}
	prefixes := []string{"cca80/" + id}
	if addr != "" && addr != id {
		prefixes = append(prefixes, "cca80/"+addr)
	}
	return prefixes
}

// topicUnderPrefix reports whether a concrete topic sits under prefix
// (prefix itself, or prefix/<child>).
func topicUnderPrefix(topic, prefix string) bool {
	if topic == prefix {
		return true
	}
	return strings.HasPrefix(topic, prefix+"/")
}

// topicUnderAny reports whether topic matches any of the concrete prefixes.
func topicUnderAny(topic string, prefixes []string) bool {
	for _, p := range prefixes {
		if topicUnderPrefix(topic, p) {
			return true
		}
	}
	return false
}

// filterSegments splits a filter on "/".
func filterSegments(filter string) []string {
	return strings.Split(filter, "/")
}

// concreteSegmentEqual matches a filter segment against a concrete prefix
// segment. Only concrete segments are supported on the prefix side.
func filterUnderPrefix(filter, prefix string) bool {
	f := filterSegments(filter)
	p := filterSegments(prefix)
	if len(f) < len(p) {
		return false
	}
	for i := 0; i < len(p); i++ {
		switch f[i] {
		case "#", "+":
			return false // wildcard cannot be proven contained by a concrete prefix
		default:
			if f[i] != p[i] {
				return false
			}
		}
	}
	// Remaining filter segments must be empty or a trailing multi-level '#'.
	rest := f[len(p):]
	for i, seg := range rest {
		if seg == "#" {
			return i == len(rest)-1 // '#' only valid as the last segment
		}
		if seg == "+" {
			return false
		}
	}
	return true
}

// filterUnderFilter reports whether every concrete topic matched by filter is
// also matched by the allowed filter. Both sides may contain '+' and '#'.
func filterUnderFilter(filter, allowed string) bool {
	f := filterSegments(filter)
	a := filterSegments(allowed)
	for i, seg := range f {
		if i >= len(a) {
			return false
		}
		switch a[i] {
		case "#":
			return true
		case "+":
			if seg == "#" {
				return false
			}
		default:
			if seg != a[i] {
				return false
			}
		}
	}
	// If allowed still has segments left, it must be a trailing '#'.
	if len(a) > len(f) {
		rest := a[len(f):]
		for i, seg := range rest {
			if seg != "#" || i != len(rest)-1 {
				return false
			}
		}
	}
	return true
}

// checkACL enforces the §3.4 ACL rules. topic is either a concrete publish
// topic or a subscription filter; write=true for publish, false for subscribe.
func checkACL(info AuthInfo, topic string, write bool) bool {
	switch info.Role {
	case "admin":
		if write {
			return topicUnderPrefix(topic, "cca80")
		}
		// read: cca80/# + $SYS/#
		return topicUnderPrefix(topic, "cca80") || topicUnderPrefix(topic, "$SYS")

	case "device":
		prefixes := allowedDevicePrefixes(info)
		if write {
			return topicUnderAny(topic, prefixes)
		}
		for _, p := range prefixes {
			if filterUnderPrefix(topic, p) {
				return true
			}
		}
		for _, extra := range info.Topics {
			if filterUnderFilter(topic, extra) {
				return true
			}
		}
		return false

	case "readonly":
		if write {
			return topic == "cca80/ping"
		}
		return filterUnderPrefix(topic, "cca80")

	default:
		return false
	}
}
