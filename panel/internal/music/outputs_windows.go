//go:build windows

package music

func detectUSBCards() (cards []string, devices []string) {
	return []string{}, []string{}
}
