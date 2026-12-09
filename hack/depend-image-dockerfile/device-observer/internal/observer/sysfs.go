package observer

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// EnrichMThreads joins the vendor's mtgpu.<index> device with its PCI and DRM nodes.
func EnrichMThreads(root string, devices []Device) error {
	for i := range devices {
		d := &devices[i]
		if d.Vendor != "mthreads" {
			continue
		}
		target, err := filepath.EvalSymlinks(filepath.Join(root, "class/misc/mtgpu."+d.Index, "device"))
		if err != nil {
			return err
		}
		d.PCIAddress = filepath.Base(target)
		paths, err := filepath.Glob(filepath.Join(target, "drm", "*"))
		if err != nil {
			return err
		}
		for _, path := range paths {
			d.DevicePaths = append(d.DevicePaths, "/dev/dri/"+filepath.Base(path))
		}
	}
	return nil
}

// Tegra exposes its integrated GPU through device-tree and thermal sysfs, not DCGM.
func ReadTegra(root string) ([]Device, error) {
	read := func(path string) (string, error) {
		b, err := os.ReadFile(filepath.Join(root, path))
		return strings.Trim(string(b), "\x00\n "), err
	}
	model, err := read("firmware/devicetree/base/model")
	if err != nil {
		return nil, err
	}
	if !strings.Contains(model, "Jetson") {
		return nil, fmt.Errorf("expected Jetson device-tree model, got %q", model)
	}
	serial, err := read("firmware/devicetree/base/serial-number")
	if err != nil {
		return nil, err
	}
	if serial == "" {
		return nil, fmt.Errorf("empty Jetson serial number")
	}
	if _, err := os.Stat(filepath.Join(root, "class/devfreq/17000000.gpu")); err != nil {
		return nil, err
	}
	d := Device{ID: "TEGRA-" + serial + "-gpu", IdentitySource: "device-tree", Vendor: "nvidia", Index: "0", Model: model, DevicePath: "/dev/nvhost-gpu", Health: "unknown", Evidence: []Metric{}, DevicePaths: []string{"/dev/nvhost-ctrl-gpu", "/dev/nvhost-as-gpu", "/dev/nvhost-tsg-gpu"}}
	zones, err := filepath.Glob(filepath.Join(root, "class/thermal/thermal_zone*"))
	if err != nil {
		return nil, err
	}
	for _, zone := range zones {
		typ, err := os.ReadFile(filepath.Join(zone, "type"))
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(string(typ)) != "gpu-thermal" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(zone, "temp"))
		if err != nil {
			return []Device{d}, err
		}
		value, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
		if err != nil {
			return []Device{d}, err
		}
		d.Evidence = append(d.Evidence, Metric{Name: "tegra_gpu_temperature_celsius", Value: value / 1000})
	}
	return []Device{d}, nil
}
