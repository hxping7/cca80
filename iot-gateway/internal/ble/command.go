package ble

import (
	"context"
	"encoding/hex"
	"strings"

	"firerouter-iot/internal/adapter"
	"firerouter-iot/internal/model"
)

// readGATT reads GATT characteristics for address and forwards readings/meta
// to the inbound handler. It returns the raw GATT result.
func (a *Adapter) readGATT(ctx context.Context, address string) (*GATTResult, error) {
	a.mu.RLock()
	be := a.backend
	a.mu.RUnlock()
	if be == nil {
		return nil, &adapter.ErrUnavailable{Protocol: "ble", Reason: ReasonUnavailable, Detail: "backend not initialized"}
	}
	if err := a.assertAvailable(); err != nil {
		return nil, err
	}

	result, err := be.ReadGATT(ctx, address)
	if err != nil {
		return nil, err
	}

	// Report telemetry readings.
	for key, val := range result.Readings {
		unit := readingUnit[key]
		a.pushInbound(adapter.Inbound{
			Protocol: "ble",
			Address:  address,
			Kind:     adapter.KindTelemetry,
			Key:      key,
			Value:    val,
			Unit:     unit,
			TS:       0,
		})
	}
	// Report meta.
	if len(result.Meta) > 0 {
		metaData := map[string]any{}
		for k, v := range result.Meta {
			metaData[k] = v
		}
		a.pushInbound(adapter.Inbound{
			Protocol: "ble",
			Address:  address,
			Kind:     adapter.KindMeta,
			Data:     metaData,
			TS:       0,
		})
	}
	rssi := result.RSSI
	a.reportAvailability(address, result.Connected, &rssi)
	return result, nil
}

// ReadGATT is the exported GATT read entry point used by the API/CLI.
func (a *Adapter) ReadGATT(ctx context.Context, address string) (*GATTResult, error) {
	return a.readGATT(ctx, address)
}

// command dispatches a BLE command.
func (a *Adapter) command(ctx context.Context, dev *model.Device, cmd adapter.Command) error {
	if err := a.assertAvailable(); err != nil {
		return err
	}
	address := ""
	if dev != nil {
		address = dev.Address
	}

	switch strings.ToLower(strings.TrimSpace(cmd.Name)) {
	case "read":
		if address == "" {
			return ErrInvalidParams
		}
		_, err := a.readGATT(ctx, address)
		return err
	case "set", "write":
		return a.writeCommand(ctx, address, cmd.Params)
	default:
		return ErrUnsupportedCommand
	}
}

// writeCommand validates params and writes a characteristic value.
func (a *Adapter) writeCommand(ctx context.Context, address string, params map[string]any) error {
	if address == "" {
		return ErrInvalidParams
	}
	if params == nil {
		return ErrInvalidParams
	}
	uuid, _ := params["characteristic"].(string)
	uuid = strings.TrimSpace(uuid)
	if uuid == "" {
		// Accept alias "uuid".
		uuid, _ = params["uuid"].(string)
		uuid = strings.TrimSpace(uuid)
	}
	rawVal, _ := params["value"].(string)
	if uuid == "" || rawVal == "" {
		return ErrInvalidParams
	}

	encoding, _ := params["encoding"].(string)
	var data []byte
	var err error
	switch strings.ToLower(encoding) {
	case "text":
		data = []byte(rawVal)
	default: // hex by default; fall back to UTF-8 when not valid hex
		if data, err = hex.DecodeString(strings.NewReplacer(":", "", " ", "", "-", "").Replace(rawVal)); err != nil {
			data = []byte(rawVal)
		}
	}

	a.mu.RLock()
	be := a.backend
	a.mu.RUnlock()
	if be == nil {
		return &adapter.ErrUnavailable{Protocol: "ble", Reason: ReasonUnavailable, Detail: "backend not initialized"}
	}
	if err := be.WriteValue(ctx, address, uuid, data); err != nil {
		return err
	}
	return nil
}
