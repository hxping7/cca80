// bleprobe is a standalone BLE diagnosis CLI for the CC-A80 board.
//
// Usage:
//
//	bleprobe -status
//	bleprobe -recover
//	bleprobe -scan -sec 8
//	bleprobe -read AA:BB:CC:DD:EE:FF [-addr hci0]
//	bleprobe -fake -status
//
// Exit code is 0 on success, 1 on failure. Output is JSON to stdout;
// errors go to stderr.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"firerouter-iot/internal/ble"
)

func main() {
	var (
		statusFlag  bool
		recoverFlag bool
		scanFlag    bool
		readAddr    string
		hci         string
		fake        bool
		sec         int
		helperPath  string
		sudoPath    string
	)
	flag.BoolVar(&statusFlag, "status", false, "print BLE status JSON")
	flag.BoolVar(&recoverFlag, "recover", false, "run BLE recovery and print result JSON")
	flag.BoolVar(&scanFlag, "scan", false, "run a discovery scan")
	flag.StringVar(&readAddr, "read", "", "read GATT for the given MAC address")
	flag.StringVar(&hci, "addr", "hci0", "HCI controller name")
	flag.BoolVar(&fake, "fake", false, "use the fake simulation backend")
	flag.IntVar(&sec, "sec", 8, "scan duration in seconds")
	flag.StringVar(&helperPath, "helper", "/usr/local/libexec/firerouter-iot-helper", "recovery helper path")
	flag.StringVar(&sudoPath, "sudo", "sudo", "sudo binary path")
	flag.Parse()

	cfg := ble.Config{
		Enabled:            true,
		Fake:               fake,
		HCI:                hci,
		HelperPath:         helperPath,
		SudoPath:           sudoPath,
		ScanDurationSec:    sec,
		PeriodicScan:       false,
		ScanIntervalSec:    60,
		OnlineTimeoutSec:   90,
		RecoverCooldownSec: 30,
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	a := ble.New(cfg, nil, logger)
	if err := a.Start(context.Background()); err != nil {
		fail("start", err)
	}
	defer a.Stop(context.Background())

	switch {
	case statusFlag:
		printJSON(a.Status())
	case recoverFlag:
		res, err := a.Recover(context.Background())
		if err != nil {
			fail("recover", err)
		}
		printJSON(res)
	case scanFlag:
		if err := a.StartScan(time.Duration(sec) * time.Second); err != nil {
			fail("scan", err)
		}
		time.Sleep(time.Duration(sec)*time.Second + 200*time.Millisecond)
		_ = a.StopScan()
		printJSON(map[string]any{"results": a.ScanResults()})
	case readAddr != "":
		res, err := a.ReadGATT(context.Background(), readAddr)
		if err != nil {
			fail("read", err)
		}
		printJSON(res)
	default:
		// Default: print status.
		printJSON(a.Status())
	}
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fail("encode", err)
	}
}

func fail(action string, err error) {
	fmt.Fprintf(os.Stderr, `{"error":"%s","detail":%q}`+"\n", action, err.Error())
	os.Exit(1)
}
