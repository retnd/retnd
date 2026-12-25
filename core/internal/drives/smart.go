package drives

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

type Kind string

const (
	KindNVMe    Kind = "nvme"
	KindSSD     Kind = "ssd"
	KindHDD     Kind = "hdd"
	KindVirtual Kind = "virtual"
	KindUnknown Kind = "unknown"
	KindNetwork Kind = "network"
)

const (
	nvmeDataUnitBytes = 512000
	bytesPerGiB       = 1 << 30
	bytesPerGB        = 1000 * 1000 * 1000
	bytesPer32MiB     = 32 << 20

	exitCommandLine = 1
	exitOpenFailed  = 2
	exitDiskFailing = 8
)

type Reading struct {
	Device             string
	DeviceType         string
	Kind               Kind
	Model              string
	Serial             string
	Firmware           string
	SizeBytes          uint64
	PowerOnHours       *uint64
	TemperatureC       *int
	HealthPassed       *bool
	CriticalWarning    *uint64
	WearUsedPercent    *float64
	ReadBytes          *uint64
	WrittenBytes       *uint64
	ReadOps            *uint64
	WriteOps           *uint64
	ReallocatedSectors *uint64
	PendingSectors     *uint64
	MediaErrors        *uint64
	ExitStatus         int
	Unavailable        string
}

type smartctlOutput struct {
	Smartctl *struct {
		ExitStatus int `json:"exit_status"`
		Messages   []struct {
			String   string `json:"string"`
			Severity string `json:"severity"`
		} `json:"messages"`
	} `json:"smartctl"`
	Device struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Protocol string `json:"protocol"`
	} `json:"device"`
	ModelName     string `json:"model_name"`
	Vendor        string `json:"vendor"`
	Product       string `json:"product"`
	SCSIVendor    string `json:"scsi_vendor"`
	SCSIProduct   string `json:"scsi_product"`
	SCSIModelName string `json:"scsi_model_name"`
	SCSITransport *struct {
		Name string `json:"name"`
	} `json:"scsi_transport_protocol"`
	SerialNumber     string `json:"serial_number"`
	FirmwareVersion  string `json:"firmware_version"`
	Revision         string `json:"revision"`
	RotationRate     *int   `json:"rotation_rate"`
	LogicalBlockSize uint64 `json:"logical_block_size"`
	UserCapacity     struct {
		Bytes uint64 `json:"bytes"`
	} `json:"user_capacity"`
	SmartSupport *struct {
		Available bool `json:"available"`
	} `json:"smart_support"`
	SmartStatus *struct {
		Passed bool `json:"passed"`
	} `json:"smart_status"`
	PowerOnTime *struct {
		Hours uint64 `json:"hours"`
	} `json:"power_on_time"`
	Temperature *struct {
		Current int `json:"current"`
	} `json:"temperature"`
	NVMeLog *struct {
		CriticalWarning uint64 `json:"critical_warning"`
		PercentageUsed  uint64 `json:"percentage_used"`
		DataUnitsRead   uint64 `json:"data_units_read"`
		DataUnitsWrite  uint64 `json:"data_units_written"`
		HostReads       uint64 `json:"host_reads"`
		HostWrites      uint64 `json:"host_writes"`
		MediaErrors     uint64 `json:"media_errors"`
		Temperature     int    `json:"temperature"`
		PowerOnHours    uint64 `json:"power_on_hours"`
	} `json:"nvme_smart_health_information_log"`
	ATA *struct {
		Table []struct {
			ID    int    `json:"id"`
			Name  string `json:"name"`
			Value int    `json:"value"`
			Raw   struct {
				Value uint64 `json:"value"`
			} `json:"raw"`
		} `json:"table"`
	} `json:"ata_smart_attributes"`
	SCSIDefects *uint64 `json:"scsi_grown_defect_list"`
	SCSIErrors  *struct {
		Read  scsiDirection `json:"read"`
		Write scsiDirection `json:"write"`
	} `json:"scsi_error_counter_log"`
}

type scsiDirection struct {
	Gigabytes string `json:"gigabytes_processed"`
}

var virtualIdentity = regexp.MustCompile(`(?i)^(qemu|vmware|vbox|virtualbox|msft|microsoft|xen|virtio|red hat|google persistentdisk|amazon elastic block store)|virtual (disk|hd)`)

func IsVirtualIdentity(vendor, model string) bool {
	return virtualIdentity.MatchString(strings.TrimSpace(vendor)) ||
		virtualIdentity.MatchString(strings.TrimSpace(model)) ||
		virtualIdentity.MatchString(strings.TrimSpace(vendor+" "+model))
}

func ParseSmartctl(raw []byte) (Reading, error) {
	var out smartctlOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		return Reading{}, fmt.Errorf("drives: smartctl output is not JSON: %w", err)
	}
	if out.Smartctl == nil {
		return Reading{}, fmt.Errorf("drives: smartctl output has no smartctl section")
	}
	r := Reading{
		Device:     out.Device.Name,
		DeviceType: out.Device.Type,
		Model:      out.ModelName,
		Serial:     out.SerialNumber,
		Firmware:   out.FirmwareVersion,
		SizeBytes:  out.UserCapacity.Bytes,
		ExitStatus: out.Smartctl.ExitStatus,
		Kind:       KindUnknown,
	}
	if r.Model == "" {
		r.Model = strings.TrimSpace(out.Vendor + " " + out.Product)
	}
	if r.Model == "" {
		r.Model = strings.TrimSpace(out.SCSIModelName)
	}
	if r.Model == "" {
		r.Model = strings.TrimSpace(out.SCSIVendor + " " + out.SCSIProduct)
	}
	if r.Firmware == "" {
		r.Firmware = out.Revision
	}
	if out.PowerOnTime != nil {
		v := out.PowerOnTime.Hours
		r.PowerOnHours = &v
	}
	if out.Temperature != nil {
		v := out.Temperature.Current
		r.TemperatureC = &v
	}
	if out.SmartStatus != nil {
		v := out.SmartStatus.Passed
		r.HealthPassed = &v
	}
	block := out.LogicalBlockSize
	if block == 0 {
		block = 512
	}

	switch {
	case out.NVMeLog != nil:
		parseNVMe(&r, out)
	case out.ATA != nil:
		parseATA(&r, out, block)
	case out.SCSIErrors != nil:
		parseSCSI(&r, out)
	}

	r.Unavailable = unavailableReason(r, out)
	if IsVirtualIdentity(out.Vendor+out.SCSIVendor, r.Model) {
		r.Kind = KindVirtual
		if r.Unavailable == "" {
			r.Unavailable = "virtual disk"
		}
	}
	if out.SCSITransport != nil && strings.EqualFold(out.SCSITransport.Name, "iSCSI") {
		r = Reading{
			Device: r.Device, DeviceType: r.DeviceType, Kind: KindVirtual, Model: r.Model, Serial: r.Serial,
			Firmware: r.Firmware, SizeBytes: r.SizeBytes, ExitStatus: r.ExitStatus,
			Unavailable: "virtual disk: an iSCSI LUN is presented by the target, so it has no health, wear or endurance log of its own",
		}
	}
	return r, nil
}

func parseNVMe(r *Reading, out smartctlOutput) {
	l := out.NVMeLog
	r.Kind = KindNVMe
	r.CriticalWarning = u64(l.CriticalWarning)
	r.WearUsedPercent = f64(float64(l.PercentageUsed))
	r.ReadBytes = u64(l.DataUnitsRead * nvmeDataUnitBytes)
	r.WrittenBytes = u64(l.DataUnitsWrite * nvmeDataUnitBytes)
	r.ReadOps = u64(l.HostReads)
	r.WriteOps = u64(l.HostWrites)
	r.MediaErrors = u64(l.MediaErrors)
	if r.PowerOnHours == nil {
		r.PowerOnHours = u64(l.PowerOnHours)
	}
	if r.TemperatureC == nil {
		t := l.Temperature
		r.TemperatureC = &t
	}
}

var remainingLifeAttributes = map[string]bool{
	"SSD_Life_Left":           true,
	"Wear_Leveling_Count":     true,
	"Media_Wearout_Indicator": true,
	"Percent_Lifetime_Remain": true,
}

func parseATA(r *Reading, out smartctlOutput, block uint64) {
	if out.RotationRate != nil && *out.RotationRate > 0 {
		r.Kind = KindHDD
	} else if out.RotationRate != nil {
		r.Kind = KindSSD
	}
	for _, a := range out.ATA.Table {
		raw := a.Raw.Value
		switch a.Name {
		case "Reallocated_Sector_Ct":
			r.ReallocatedSectors = u64(raw & 0xffffffff)
		case "Current_Pending_Sector":
			r.PendingSectors = u64(raw & 0xffffffff)
		case "Total_LBAs_Written":
			r.WrittenBytes = u64(raw * block)
		case "Total_LBAs_Read":
			r.ReadBytes = u64(raw * block)
		case "Lifetime_Writes_GiB":
			r.WrittenBytes = u64(raw * bytesPerGiB)
		case "Lifetime_Reads_GiB":
			r.ReadBytes = u64(raw * bytesPerGiB)
		case "Host_Writes_32MiB":
			r.WrittenBytes = u64(raw * bytesPer32MiB)
		case "Host_Reads_32MiB":
			r.ReadBytes = u64(raw * bytesPer32MiB)
		default:
			if remainingLifeAttributes[a.Name] && a.Value > 0 && a.Value <= 100 {
				r.WearUsedPercent = f64(float64(100 - a.Value))
			}
		}
	}
}

func parseSCSI(r *Reading, out smartctlOutput) {
	if out.RotationRate != nil && *out.RotationRate > 0 {
		r.Kind = KindHDD
	} else {
		r.Kind = KindSSD
	}
	if out.SCSIDefects != nil {
		r.ReallocatedSectors = u64(*out.SCSIDefects)
	}
	if v, ok := gigabytes(out.SCSIErrors.Read.Gigabytes); ok {
		r.ReadBytes = u64(v)
	}
	if v, ok := gigabytes(out.SCSIErrors.Write.Gigabytes); ok {
		r.WrittenBytes = u64(v)
	}
}

func gigabytes(s string) (uint64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || f < 0 {
		return 0, false
	}
	return uint64(math.Round(f * bytesPerGB)), true
}

func unavailableReason(r Reading, out smartctlOutput) string {
	if r.ExitStatus&exitCommandLine != 0 {
		return "smartctl refused the command line: " + firstError(out)
	}
	if r.ExitStatus&exitOpenFailed != 0 {
		return "smartctl could not open the device: " + firstError(out)
	}
	if out.SmartSupport != nil && !out.SmartSupport.Available {
		return "the drive does not offer SMART"
	}
	hasData := r.WrittenBytes != nil || r.ReadBytes != nil || r.WearUsedPercent != nil ||
		r.HealthPassed != nil || r.PowerOnHours != nil || r.TemperatureC != nil
	if !hasData {
		return "smartctl returned no SMART data: " + firstError(out)
	}
	return ""
}

func firstError(out smartctlOutput) string {
	for _, m := range out.Smartctl.Messages {
		if m.Severity == "error" {
			return m.String
		}
	}
	if len(out.Smartctl.Messages) > 0 {
		return out.Smartctl.Messages[0].String
	}
	return "no message"
}

func DiskFailing(r Reading) bool {
	return r.ExitStatus&exitDiskFailing != 0 || (r.HealthPassed != nil && !*r.HealthPassed)
}

func u64(v uint64) *uint64 { return &v }

func f64(v float64) *float64 { return &v }
