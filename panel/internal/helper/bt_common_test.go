package helper

import (
	"strings"
	"testing"
)

func TestNormalizeBTMAC(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"66:77:88:99:aa:01", "66:77:88:99:AA:01"},
		{"AA:BB:CC:DD:EE:FF", "AA:BB:CC:DD:EE:FF"},
		{" 00:11:22:33:44:55 ", "00:11:22:33:44:55"},
	}
	for _, tc := range valid {
		got, err := NormalizeBTMAC(tc.in)
		if err != nil {
			t.Errorf("NormalizeBTMAC(%q) error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeBTMAC(%q)=%q, want %q", tc.in, got, tc.want)
		}
	}
	invalid := []string{
		"", "   ", "66:77:88:99:aa", "66:77:88:99:aa:01:02", "66:77:88:99:aa:zz",
		"6:77:88:99:aa:01", "66-77-88-99-aa-01", "FF:FF:FF:FF:FF:FF", "ff:ff:ff:ff:ff:ff",
	}
	for _, in := range invalid {
		if _, err := NormalizeBTMAC(in); err == nil {
			t.Errorf("NormalizeBTMAC(%q) expected error", in)
		}
	}
}

func TestParseBTInfoAndShow(t *testing.T) {
	infoOut := "\x1b[0;94m[CHG]\x1b[0m Device 66:77:88:99:AA:01 Name: BT Speaker\r\n" +
		"Device 66:77:88:99:AA:01 (public)\r\n" +
		"\tName: BT Speaker\r\n" +
		"\tAlias: BT Speaker\r\n" +
		"\tPaired: yes\r\n" +
		"\tTrusted: yes\r\n" +
		"\tConnected: no\r\n"
	info := parseBTInfo(infoOut)
	if !info.Found || !info.Paired || !info.Trusted || info.Connected {
		t.Fatalf("unexpected info: %+v", info)
	}
	unknown := parseBTInfo("Device 00:11:22:33:44:55 not available\n")
	if unknown.Found || unknown.Paired || unknown.Connected {
		t.Fatalf("unknown device should not be found: %+v", unknown)
	}
	show := "\x1b[0;94mController\x1b[0m 00:1A:7D:DA:71:13 (public)\r\n\tName: cubieboard4\r\n\tPowered: yes\r\n\tDiscovering: no\r\n"
	avail, powered, addr, name, discovering := parseBTShow(show)
	if !avail || !powered || addr != "00:1A:7D:DA:71:13" || name != "cubieboard4" || discovering {
		t.Fatalf("unexpected show parse: avail=%v powered=%v addr=%q name=%q discovering=%v", avail, powered, addr, name, discovering)
	}
	devs := parseBTDevices("\x1b[0;94mDevice\x1b[0m 66:77:88:99:aa:02 BT Headset\r\n")
	if len(devs) != 1 || devs[0]["mac"] != "66:77:88:99:AA:02" || devs[0]["name"] != "BT Headset" {
		t.Fatalf("unexpected devices parse: %#v", devs)
	}
}

func TestBTFailureReasonAndMessages(t *testing.T) {
	if got := btFailureReason("Failed to pair: org.bluez.Error.AuthenticationFailed"); !strings.Contains(got, "配对认证失败") {
		t.Errorf("AuthenticationFailed reason=%q", got)
	}
	if got := btFailureReason("Device 00:11:22:33:44:55 not available"); !strings.Contains(got, "设备不可用") {
		t.Errorf("not available reason=%q", got)
	}
	if got := btFailureReason("Failed to connect: org.bluez.Error.ConnectionAttemptFailed"); !strings.Contains(got, "连接失败") {
		t.Errorf("connection failed reason=%q", got)
	}
	if got := btFailureReason("Waiting to connect to bluetoothd...\n[CHG] Device ...\nAgent registered\n"); got != "" {
		t.Errorf("noise-only output should yield empty reason, got %q", got)
	}
	msg := btPairErrMessage("Device 00:11:22:33:44:55 not available")
	for _, want := range []string{"配对失败", "设备不可用", "配对模式", "SSH bluetoothctl", "交互配对"} {
		if !strings.Contains(msg, want) {
			t.Errorf("pair message missing %q: %s", want, msg)
		}
	}
	msg2 := btPairErrMessage("Failed to pair: org.bluez.Error.AuthenticationFailed")
	if !strings.Contains(msg2, "配对认证失败") || !strings.Contains(msg2, "交互配对") {
		t.Errorf("authentication pair message=%q", msg2)
	}
}
