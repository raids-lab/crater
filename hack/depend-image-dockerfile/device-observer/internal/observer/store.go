package observer

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const eventLimit = 256

type inventoryState struct {
	Version      int      `json:"version"`
	Node         string   `json:"node"`
	Sequence     uint64   `json:"sequence"`
	Devices      []Device `json:"devices"`
	Events       []Event  `json:"events"`
	HealthSource string   `json:"healthSource"`
}

type Inventory struct {
	path  string
	state inventoryState
}

// OpenInventory fails on corrupt or foreign state instead of losing its baseline.
func OpenInventory(path, node string) (*Inventory, error) {
	i := &Inventory{path: path, state: inventoryState{Version: 1, Node: node, Devices: []Device{}, Events: []Event{}}}
	data, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(data, &i.state); err != nil {
			return nil, fmt.Errorf("decode inventory: %w", err)
		}
		if i.state.Version != 1 || i.state.Node != node {
			return nil, fmt.Errorf("inventory version or node mismatch")
		}
		return i, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	return i, nil
}

func (i *Inventory) save() error {
	return WriteState(i.path, i.state, 0600)
}

// WriteState durably replaces an Observer-owned state file in the same directory.
func WriteState(path string, value any, mode os.FileMode) error {
	return writeFile(path, mode, func(w io.Writer) error {
		return json.NewEncoder(w).Encode(value)
	})
}

func writeFile(path string, mode os.FileMode, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".observer-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if err = write(f); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
