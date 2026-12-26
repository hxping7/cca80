package proxy

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func detectCore(name string) CoreInfo {
	candidates := []string{}
	if p, err := exec.LookPath(name); err == nil {
		candidates = append(candidates, p)
	}
	for _, dir := range []string{"/usr/local/bin", "/usr/bin"} {
		candidates = append(candidates, filepath.Join(dir, name))
	}
	for _, c := range candidates {
		cmd := exec.Command(c, "version")
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		out, err := cmd.Output()
		_ = ctx
		cancel()
		if err != nil {
			continue
		}
		version := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
		return CoreInfo{Installed: true, Path: c, Version: version}
	}
	return CoreInfo{Installed: false}
}
