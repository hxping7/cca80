//go:build linux

package music

import (
	"os/exec"
	"strings"
)

func detectUSBCards() (cards []string, devices []string) {
	cards = []string{}
	devices = []string{}
	out, err := exec.Command("aplay", "-l").Output()
	if err != nil {
		return cards, devices
	}
	currentIsUSB := false
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "card ") {
			desc := strings.ToLower(line)
			currentIsUSB = strings.Contains(desc, "usb")
			if currentIsUSB {
				parts := strings.SplitN(line, ":", 2)
				if len(parts) == 2 {
					cards = append(cards, strings.TrimSpace(parts[1]))
				}
			}
		} else if strings.HasPrefix(line, "  device") && currentIsUSB {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				devices = append(devices, strings.TrimSpace(parts[1]))
			}
		}
	}
	return cards, devices
}
