package observer

import (
	"strings"
	"time"
)

// These fields are optional evidence. Their absence never implies a device fault.
func unavailableHealthMetrics(vendor string, evidence []Metric, now time.Time) []string {
	var names []string
	switch vendor {
	case "nvidia", "mthreads":
		names = []string{
			"DCGM_FI_DEV_XID_ERRORS", "DCGM_FI_DEV_ECC_SBE_VOL_TOTAL", "DCGM_FI_DEV_ECC_DBE_VOL_TOTAL",
			"DCGM_FI_DEV_ECC_SBE_AGG_TOTAL", "DCGM_FI_DEV_ECC_DBE_AGG_TOTAL",
			"DCGM_FI_DEV_RETIRED_SBE", "DCGM_FI_DEV_RETIRED_DBE", "DCGM_FI_DEV_RETIRED_PENDING",
			"DCGM_FI_DEV_UNCORRECTABLE_REMAPPED_ROWS", "DCGM_FI_DEV_CORRECTABLE_REMAPPED_ROWS",
			"DCGM_FI_DEV_ROW_REMAP_FAILURE", "DCGM_FI_DEV_PCIE_REPLAY_COUNTER",
			"DCGM_FI_DEV_NVLINK_CRC_FLIT_ERROR_COUNT_TOTAL", "DCGM_FI_DEV_NVLINK_CRC_DATA_ERROR_COUNT_TOTAL",
			"DCGM_FI_DEV_NVLINK_REPLAY_ERROR_COUNT_TOTAL", "DCGM_FI_DEV_NVLINK_RECOVERY_ERROR_COUNT_TOTAL",
			"DCGM_FI_DEV_THERMAL_VIOLATION",
		}
	case "ascend":
		names = []string{"npu_chip_info_health_status", "npu_chip_info_error_code"}
	case "iluvatar":
		names = []string{"ix_xid_errors", "ix_ecc_sbe_vol_status", "ix_ecc_dbe_vol_status"}
	case "metax":
		names = []string{"mx_gpu_state", "mx_ras_status"}
	}
	unavailable := []string{}
	for _, name := range names {
		found := false
		for _, m := range evidence {
			matches := m.Name == name || (name == "npu_chip_info_error_code" && strings.HasPrefix(m.Name, name))
			if !matches || !fresh(m, now) {
				continue
			}
			if (name == "npu_chip_info_health_status" || name == "mx_gpu_state") && m.Value != 0 && m.Value != 1 {
				continue
			}
			found = true
			break
		}
		if !found {
			unavailable = append(unavailable, name)
		}
	}
	return unavailable
}
