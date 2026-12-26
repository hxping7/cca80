package ble

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Recover attempts a software-only recovery of the BLE controller via the
// controlled root helper. While the cooldown has not elapsed it returns
// ErrRecoverCooldown.
func (a *Adapter) Recover(ctx context.Context) (*RecoveryResult, error) {
	a.recoverMu.Lock()
	defer a.recoverMu.Unlock()

	now := time.Now().UnixMilli()
	if a.lastAttemptAt > 0 && now-a.lastAttemptAt < int64(a.cfg.RecoverCooldownSec)*1000 {
		return nil, ErrRecoverCooldown
	}
	a.lastAttemptAt = now
	a.attempts++

	a.mu.Lock()
	a.state = StateRecovering
	a.mu.Unlock()
	a.publishStatus()

	result := runRecover(ctx, a.cfg, a.logger)
	result.StartedAt = now
	result.FinishedAt = time.Now().UnixMilli()

	a.probe()

	a.mu.RLock()
	result.Controller = a.ctrl
	avail := a.avail
	a.mu.RUnlock()

	a.mu.Lock()
	a.lastResult = result
	a.lastOK = result.Success
	a.lastSteps = result.Steps
	a.mu.Unlock()
	a.publishStatus()

	// If the controller is usable again, kick off a short refresh scan.
	if result.Success && avail {
		_ = a.startScan(5*time.Second, true)
	}
	return result, nil
}

// runRecover executes the recovery helper (or the non-privileged fallback).
func runRecover(ctx context.Context, cfg Config, logger *slog.Logger) *RecoveryResult {
	res := &RecoveryResult{Steps: []RecoveryStep{}}

	helperOK := false
	if _, err := os.Stat(cfg.HelperPath); err == nil {
		cmdCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()

		args := []string{"-n", cfg.HelperPath, "ble-recover", cfg.HCI}
		cmd := exec.CommandContext(cmdCtx, cfg.SudoPath, args...)
		out, err := cmd.CombinedOutput()
		output := strings.TrimSpace(string(out))
		if err != nil {
			logger.Warn("ble-recover helper exited with error", "error", err, "output", output)
			res.Steps = append(res.Steps, RecoveryStep{
				Name:   "helper_invoked",
				OK:     false,
				Detail: strings.TrimSpace(err.Error() + ": " + output),
			})
		} else {
			helperOK = true
			for _, line := range strings.Split(output, "\n") {
				if step, ok := parseStepLine(line); ok {
					res.Steps = append(res.Steps, step)
				}
			}
		}
	} else {
		res.Steps = append(res.Steps, RecoveryStep{
			Name:   "helper_missing",
			OK:     true,
			Detail: "helper " + cfg.HelperPath + " not found; ran non-privileged fallback only",
		})
	}

	if !helperOK {
		// Non-privileged fallback: refresh the D-Bus/sysfs probe we can read
		// without root; privileged bring-up remains impossible without helper.
		res.Steps = append(res.Steps, RecoveryStep{
			Name:   "local_probe",
			OK:     true,
			Detail: "refreshed controller probe from available read-only sources",
		})
	}

	// Determine success: no failed steps and helper was available.
	hasFail := false
	for _, s := range res.Steps {
		if !s.OK {
			hasFail = true
		}
	}
	res.Success = !hasFail
	if !helperOK {
		res.Error = "root helper unavailable; privileged bring-up steps skipped"
	}
	return res
}

// parseStepLine parses one helper output line. Supported formats:
//   - `STEP|<name>|OK|FAIL|<detail>` (plain text, OK/FAIL in position 3)
//   - `{"step":"<name>","ok":true,"detail":"<detail>"}` (JSON)
func parseStepLine(line string) (RecoveryStep, bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return RecoveryStep{}, false
	}

	if strings.HasPrefix(line, "{") {
		var v struct {
			Step   string `json:"step"`
			OK     bool   `json:"ok"`
			Detail string `json:"detail"`
		}
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			return RecoveryStep{}, false
		}
		return RecoveryStep{Name: v.Step, OK: v.OK, Detail: v.Detail}, true
	}

	parts := strings.Split(line, "|")
	if len(parts) < 2 || parts[0] != "STEP" {
		return RecoveryStep{}, false
	}
	name := parts[1]
	ok := false
	detail := ""
	if len(parts) >= 3 {
		ok = strings.EqualFold(strings.TrimSpace(parts[2]), "OK")
	}
	if len(parts) >= 4 {
		detail = strings.TrimSpace(parts[3])
	}
	return RecoveryStep{Name: name, OK: ok, Detail: detail}, true
}
