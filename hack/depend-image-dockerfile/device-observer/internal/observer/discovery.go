package observer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var drmNode = regexp.MustCompile(`^(card[0-9]+|renderD[0-9]+)$`)

var pciComponent = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-7]$`)

// DiscoverDevices enumerates hardware independently of optional health exporters.
// A PCI location is explicitly provisional: it is not a hardware serial number.
func DiscoverDevices(ctx context.Context, node, sysfs, proc string) ([]Device, error) {
	out := []Device{}
	var errs []error
	root := filepath.Join(sysfs, "bus/pci/devices")
	entries, err := os.ReadDir(root)
	if err != nil {
		errs = append(errs, err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return out, errors.Join(append(errs, err)...)
		}
		path := filepath.Join(root, entry.Name())
		class, err := readHex(filepath.Join(path, "class"))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		// Display controllers, processing accelerators and coprocessors. This
		// excludes a GPU vendor's audio, USB, NIC and PCI bridge functions.
		if class>>16 != 0x03 && class>>16 != 0x12 && class>>8 != 0x0b40 {
			continue
		}
		vendor, err := readHex(filepath.Join(path, "vendor"))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		device, err := readHex(filepath.Join(path, "device"))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if managementDisplay(fmt.Sprintf("0x%04x", vendor), fmt.Sprintf("0x%04x", device)) {
			continue
		}
		name := map[uint64]string{0x10de: "nvidia", 0x19e5: "ascend", 0x1ed5: "mthreads", 0x1e3e: "iluvatar", 0x9999: "metax"}[vendor]
		if name == "" {
			name = fmt.Sprintf("pci-%04x", vendor)
		}
		d := Device{ID: "PCI-" + node + "-" + entry.Name(), IdentitySource: "pci-location", Vendor: name,
			PCIAddress: entry.Name(), PCIVendorID: fmt.Sprintf("0x%04x", vendor), PCIDeviceID: fmt.Sprintf("0x%04x", device),
			Health: "unknown", Evidence: []Metric{}, UnavailableMetrics: unavailableHealthMetrics(name, nil, time.Now())}
		if driver, err := os.Readlink(filepath.Join(path, "driver")); err == nil {
			d.Driver = filepath.Base(driver)
		} else if !os.IsNotExist(err) {
			errs = append(errs, err)
		}
		if name == "nvidia" {
			if err := readNVIDIAIdentity(proc, &d); err != nil {
				errs = append(errs, err)
			}
		}
		if name == "iluvatar" {
			if err := readIluvatarPath(sysfs, path, &d); err != nil {
				errs = append(errs, err)
			}
		}
		out = append(out, d)
	}
	if err := discoverDevicePaths(sysfs, out); err != nil {
		errs = append(errs, err)
	}
	model, err := os.ReadFile(filepath.Join(sysfs, "firmware/devicetree/base/model"))
	if err == nil && strings.Contains(string(model), "Jetson") {
		tegra, err := ReadTegra(sysfs)
		out = append(out, tegra...)
		if err != nil {
			errs = append(errs, err)
		}
	} else if err != nil && !os.IsNotExist(err) {
		errs = append(errs, err)
	}
	return out, errors.Join(errs...)
}

func readHex(path string) (uint64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 0, 32)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", path, err)
	}
	return n, nil
}

func readNVIDIAIdentity(proc string, d *Device) error {
	b, err := os.ReadFile(filepath.Join(proc, "driver/nvidia/gpus", d.PCIAddress, "information"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "Model":
			d.Model = value
		case "GPU UUID":
			if strings.HasPrefix(value, "GPU-") {
				d.Aliases, d.ID, d.IdentitySource = []string{d.ID}, value, "driver"
			}
		case "Device Minor":
			if _, err := strconv.ParseUint(value, 10, 32); err == nil {
				d.DevicePath = "/dev/nvidia" + value
			}
		}
	}
	return nil
}

// sysfs char-device links and class links establish paths without inferring a
// vendor's device index from PCI order or from a DRM card number.
func discoverDevicePaths(sysfs string, devices []Device) error {
	var errs []error
	for _, dir := range []string{"dev/char", "class/drm", "class/misc", "class/devdrv", "class/davinci", "class/nvidia"} {
		entries, err := os.ReadDir(filepath.Join(sysfs, dir))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, entry := range entries {
			if entry.Type().IsRegular() {
				continue
			}
			path := filepath.Join(sysfs, dir, entry.Name())
			target, err := filepath.EvalSymlinks(filepath.Join(path, "device"))
			if os.IsNotExist(err) {
				target, err = filepath.EvalSymlinks(path)
			}
			if err != nil {
				if !os.IsNotExist(err) {
					errs = append(errs, err)
				}
				continue
			}
			pci := ""
			for _, part := range strings.Split(target, string(filepath.Separator)) {
				if pciComponent.MatchString(part) {
					pci = part
				}
			}
			if pci == "" {
				continue
			}
			devname := ""
			if b, err := os.ReadFile(filepath.Join(path, "uevent")); err == nil {
				for _, line := range strings.Split(string(b), "\n") {
					if strings.HasPrefix(line, "DEVNAME=") {
						devname = "/dev/" + strings.TrimPrefix(line, "DEVNAME=")
					}
				}
			} else if !os.IsNotExist(err) {
				errs = append(errs, err)
			}
			if devname == "" && dir == "class/drm" && drmNode.MatchString(entry.Name()) {
				devname = "/dev/dri/" + entry.Name()
			}
			if devname == "" && dir != "dev/char" {
				devname = "/dev/" + entry.Name()
			}
			if !acceleratorMount(devname) || auxiliaryDevice(devname) {
				continue
			}
			for i := range devices {
				if devices[i].PCIAddress == pci && !slices.Contains(devices[i].DevicePaths, devname) {
					devices[i].DevicePaths = append(devices[i].DevicePaths, devname)
				}
			}
		}
	}
	for i := range devices {
		slices.Sort(devices[i].DevicePaths)
	}
	return errors.Join(errs...)
}

// These exact PCI functions provide server management display output, not compute cards.
func managementDisplay(vendor, device string) bool {
	return vendor == "0x102b" && (device == "0x0534" || device == "0x0536") ||
		vendor == "0x1a03" && device == "0x2000" ||
		vendor == "0x19e5" && device == "0x1711"
}

// Iluvatar exposes the PCI-to-character-device mapping through its minor attribute.
func readIluvatarPath(sysfs, pci string, d *Device) error {
	value, err := os.ReadFile(filepath.Join(pci, "minor"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	minor, err := strconv.ParseUint(strings.TrimSpace(string(value)), 10, 32)
	if err != nil {
		return fmt.Errorf("iluvatar minor: %w", err)
	}
	name := fmt.Sprintf("iluvatar%d", minor)
	dev, err := os.ReadFile(filepath.Join(sysfs, "class/iluvatar-sys", name, "dev"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	_, actual, ok := strings.Cut(strings.TrimSpace(string(dev)), ":")
	if ok && actual == strconv.FormatUint(minor, 10) {
		d.DevicePath = "/dev/" + name
	}
	return nil
}
