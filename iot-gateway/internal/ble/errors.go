// Package errors exported by the BLE adapter (docs/CONTRACT.md §5.1).
package ble

import "errors"

// ErrUnsupportedCommand is returned when the command name is not supported
// over BLE (API maps it to 400 unsupported_command).
var ErrUnsupportedCommand = errors.New("ble: unsupported command")

// ErrInvalidParams is returned when the command params are missing or malformed
// (API maps it to 400 invalid_params).
var ErrInvalidParams = errors.New("ble: invalid params")

// ErrRecoverCooldown is returned by Recover while the recovery cooldown has not
// elapsed (API maps it to 429 recover_rate_limited).
var ErrRecoverCooldown = errors.New("ble: recovery cooldown active")
