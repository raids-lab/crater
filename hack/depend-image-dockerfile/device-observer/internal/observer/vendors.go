package observer

import "strings"

// These are exporter fields verified on the corresponding vendor's live exporter.
func selectedMetric(name string) bool {
	switch name {
	case "DCGM_FI_DEV_XID_ERRORS", "DCGM_FI_DEV_ECC_DBE_VOL_TOTAL", "DCGM_FI_DEV_ECC_DBE_AGG_TOTAL",
		"DCGM_FI_DEV_GPU_TEMP", "DCGM_FI_DEV_MEMORY_TEMP", "DCGM_FI_DEV_MEM_EDC_UNCORRECTABLE_COUNTER_TOTAL",
		"DCGM_FI_DEV_ECC_SBE_VOL_TOTAL", "DCGM_FI_DEV_ECC_SBE_AGG_TOTAL", "DCGM_FI_DEV_PCIE_REPLAY_COUNTER",
		"DCGM_FI_DEV_RETIRED_SBE", "DCGM_FI_DEV_RETIRED_DBE", "DCGM_FI_DEV_RETIRED_PENDING",
		"DCGM_FI_DEV_UNCORRECTABLE_REMAPPED_ROWS", "DCGM_FI_DEV_CORRECTABLE_REMAPPED_ROWS", "DCGM_FI_DEV_ROW_REMAP_FAILURE",
		"DCGM_FI_DEV_NVLINK_CRC_FLIT_ERROR_COUNT_TOTAL", "DCGM_FI_DEV_NVLINK_CRC_DATA_ERROR_COUNT_TOTAL",
		"DCGM_FI_DEV_NVLINK_REPLAY_ERROR_COUNT_TOTAL", "DCGM_FI_DEV_NVLINK_RECOVERY_ERROR_COUNT_TOTAL", "DCGM_FI_DEV_THERMAL_VIOLATION",
		"npu_chip_info_health_status", "npu_chip_info_temperature", "npu_chip_info_name",
		"ix_xid_errors", "ix_ecc_dbe_vol_status", "ix_ecc_sbe_vol_status", "ix_temperature",
		"mx_gpu_state", "mx_ras_status", "mx_board_core_temp", "mx_chip_hotspot_temp":
		return true
	}
	return strings.HasPrefix(name, "npu_chip_info_error_code")
}

func exporterDevice(vendor string, l map[string]string) Device {
	d := Device{Vendor: vendor, IdentitySource: "exporter", Health: "unknown", Evidence: []Metric{}}
	switch vendor {
	case "nvidia", "mthreads":
		d.ID, d.Index, d.Model, d.PCIAddress = l["UUID"], l["gpu"], l["modelName"], l["pci_bus_id"]
		if l["device"] != "" {
			d.DevicePath = "/dev/" + l["device"]
		}
		if vendor == "mthreads" && d.Index != "" {
			d.DevicePath = "/dev/mtgpu." + d.Index
		}
	case "ascend":
		d.ID, d.Index, d.Model, d.PCIAddress = l["vdie_id"], l["id"], l["model_name"], l["pcie_bus_info"]
		if d.Index != "" {
			d.DevicePath = "/dev/davinci" + d.Index
		}
	case "iluvatar":
		d.ID, d.Index, d.Model = l["uuid"], l["gpu"], l["name"]
		if d.Index != "" {
			d.DevicePath = "/dev/iluvatar" + d.Index
		}
	case "metax":
		d.ID, d.Index, d.Model = l["uuid"], l["deviceId"], l["modelName"]
	}
	d.PCIAddress = normalizePCI(d.PCIAddress)
	return d
}

func resourceVendor(resource string) string {
	for prefix, vendor := range map[string]string{"nvidia.com/": "nvidia", "huawei.com/": "ascend", "iluvatar.com/": "iluvatar", "metax-tech.com/": "metax", "mthreads.com/": "mthreads"} {
		if strings.HasPrefix(resource, prefix) {
			return vendor
		}
	}
	switch resource {
	case "nvidia", "ascend", "iluvatar", "metax", "mthreads":
		return resource
	}
	return ""
}
