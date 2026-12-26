package main

import (
	"bufio"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/safety"
)

func newThermalCollector(interval time.Duration) *thermalCollector {
	return newThermalCollectorWith(interval, collectThermalSensors)
}

func (s *moduleServer) registerThermal(mux *http.ServeMux) {
	mux.HandleFunc("/v1/sensors", getOnly(func(w http.ResponseWriter, _ *http.Request) {
		sensors, scanned := s.thermal.snapshotForRequest()
		writeJSON(w, http.StatusOK, map[string]any{
			"sensors":           sensors,
			"sensor_count":      len(sensors),
			"scanned_at":        scanned,
			"cache_seconds":     int(s.thermal.interval.Seconds()),
			"optional_smartctl": commandExists("smartctl"),
		})
	}))
}

func collectThermalSensors(now time.Time) []thermalSensor {
	var sensors []thermalSensor
	seen := map[string]bool{}
	zoneNames := map[string]bool{}

	add := func(sensor thermalSensor) {
		key := thermalDedupKey(sensor)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		sensors = append(sensors, sensor)
	}

	zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*")
	for _, zone := range zones {
		tempPath := filepath.Join(zone, "temp")
		temp, ok := readTemperature(tempPath)
		if !ok {
			continue
		}
		name := firstNonEmpty(readTrimmed(filepath.Join(zone, "type")), filepath.Base(zone))
		zoneNames[thermalNameKey(name)] = true
		category := thermalCategory(name, tempPath)
		sensor := makeThermalSensor(filepath.Base(zone), name, category, tempPath, temp, now)
		sensor.Name = thermalDisplayName(sensor.Name, sensor.Category, sensor.SensorIndex)
		add(sensor)
	}

	hwmons, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, hwmon := range hwmons {
		hwName := firstNonEmpty(readTrimmed(filepath.Join(hwmon, "name")), filepath.Base(hwmon))
		inputs, _ := filepath.Glob(filepath.Join(hwmon, "temp*_input"))
		for _, input := range inputs {
			temp, ok := readTemperature(input)
			if !ok {
				continue
			}
			base := strings.TrimSuffix(filepath.Base(input), "_input")
			label := readTrimmed(filepath.Join(hwmon, base+"_label"))
			if isMirroredHwmonSensor(hwName, label, zoneNames) {
				continue
			}
			name := hwName
			if label != "" {
				name += " · " + label
			} else {
				name += " · " + base
			}
			category := thermalCategory(name, input)
			add(makeThermalSensor(filepath.Base(hwmon)+"/"+base, name, category, input, temp, now))
		}
	}

	for _, sensor := range collectNDMCThermals(now) {
		add(sensor)
	}
	for _, sensor := range collectDebugFSThermals(now) {
		add(sensor)
	}
	// SMART is intentionally manual-only: never wake an idle drive from the 30s thermal poll.
	// The storage provider reuses cached manual SMART data and device-addressed hwmon.
	for _, disk := range userBlockDevices(readAllBlockDevices(nil)) {
		if reading, ok := doctorTemperatureForDisk(disk.Name, now); ok {
			identity := doctorSmartIdentity(disk.Name)
			model := disk.Model
			if smart, ok := doctorLatestSMART(identity); ok && smart.Model != "" {
				model = smart.Model
			}
			if model == "" {
				model = disk.Name
			}
			add(makeThermalSensor("disk:"+identity, model, "storage", reading.Source, reading.Celsius, reading.At))
		}
	}

	sort.Slice(sensors, func(i, j int) bool {
		if sensors[i].Category != sensors[j].Category {
			return thermalCategoryOrder(sensors[i].Category) < thermalCategoryOrder(sensors[j].Category)
		}
		if sensors[i].Role != sensors[j].Role {
			return sensors[i].Role < sensors[j].Role
		}
		if sensors[i].SensorIndex != sensors[j].SensorIndex {
			return sensors[i].SensorIndex < sensors[j].SensorIndex
		}
		if sensors[i].TempC != sensors[j].TempC {
			return sensors[i].TempC > sensors[j].TempC
		}
		return sensors[i].Name < sensors[j].Name
	})
	return sensors
}

func thermalDisplayName(name, category string, index int) string {
	lower := thermalNameKey(name)
	switch {
	case lower == "cpu-thermal" || lower == "soc_thermal":
		return "CPU / SoC"
	}
	return name
}

func keeneticWiFiDisplayName(index int) string {
	switch index {
	case 0:
		return "Wi-Fi 2.4 GHz"
	case 1:
		return "Wi-Fi 5 GHz"
	case 2:
		return "Wi-Fi 6 GHz"
	default:
		return "Wi-Fi radio " + strconv.Itoa(index)
	}
}
func thermalNameKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func isMirroredHwmonSensor(hwName, label string, zoneNames map[string]bool) bool {
	if strings.TrimSpace(label) != "" {
		return false
	}
	return zoneNames[thermalNameKey(hwName)]
}

func thermalDedupKey(sensor thermalSensor) string {
	source := sensor.Source
	if strings.HasPrefix(source, "/sys/") {
		if real, err := filepath.EvalSymlinks(source); err == nil {
			source = real
		}
		return "sys:" + source
	}
	return strings.ToLower(sensor.Category + ":" + sensor.Name + ":" + source)
}

func makeThermalSensor(id, name, category, source string, temp float64, now time.Time) thermalSensor {
	warn, critical := thermalThresholds(category)
	status := "ok"
	if temp >= critical {
		status = "critical"
	} else if temp >= warn {
		status = "warn"
	}
	role, index, detail := thermalRole(name, category)
	return thermalSensor{
		ID: id, Name: name, Category: category, Role: role, SensorIndex: index, Detail: detail, Source: source, TempC: temp,
		Status: status, WarnC: warn, CriticalC: critical, UpdatedAt: now,
	}
}

func thermalRole(name, category string) (string, int, string) {
	lower := thermalNameKey(name)
	switch {
	case lower == "soc_thermal" || strings.Contains(lower, "cpu-thermal"):
		return "soc", 0, ""
	case strings.HasPrefix(lower, "mcusys_thermal"):
		index := trailingIndex(lower, "mcusys_thermal")
		detail := ""
		if index == 0 {
			detail = "0-1"
		} else if index == 1 {
			detail = "2-3"
		}
		return "cpu", index, detail
	case strings.HasPrefix(lower, "eth2p5g_thermal"):
		return "ethernet_2_5g", trailingIndex(lower, "eth2p5g_thermal"), ""
	case strings.HasPrefix(lower, "ethsys_thermal"):
		return "ethernet", trailingIndex(lower, "ethsys_thermal"), ""
	case strings.HasPrefix(lower, "tops_thermal"):
		return "tops", trailingIndex(lower, "tops_thermal"), ""
	case category == "wifi":
		return "wifi", 0, ""
	case category == "storage":
		return "storage", 0, ""
	case category == "board":
		return "board", 0, ""
	case category == "ethernet":
		return "ethernet", 0, ""
	default:
		return "other", 0, ""
	}
}

func trailingIndex(value, prefix string) int {
	raw := strings.TrimPrefix(value, prefix)
	index, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	return index
}

func thermalCategory(name, source string) string {
	text := strings.ToLower(name + " " + source)
	switch {
	case strings.Contains(text, "nvme"), strings.Contains(text, "ssd"),
		strings.Contains(text, "hdd"), strings.Contains(text, "disk"),
		strings.Contains(text, "ata"):
		return "storage"
	case strings.Contains(text, "wifi"), strings.Contains(text, "wlan"),
		strings.Contains(text, "phy") && !strings.Contains(text, "eth2p5g"),
		strings.Contains(text, "radio"), strings.Contains(text, "mt76"),
		strings.Contains(text, "ath"):
		return "wifi"
	case strings.Contains(text, "eth2p5g"), strings.Contains(text, "ethsys"):
		return "ethernet"
	case strings.Contains(text, "pmic"), strings.Contains(text, "board"),
		strings.Contains(text, "pcb"), strings.Contains(text, "ambient"),
		strings.Contains(text, "switch"):
		return "board"
	case strings.Contains(text, "cpu"), strings.Contains(text, "soc"),
		strings.Contains(text, "mcusys"), strings.Contains(text, "tops"),
		strings.Contains(text, "thermal_zone"), strings.Contains(text, "cpu-thermal"):
		return "soc"
	default:
		return "other"
	}
}

func thermalThresholds(category string) (float64, float64) {
	switch category {
	case "storage":
		return 55, 65
	case "wifi":
		return 75, 90
	case "soc":
		return 75, 90
	case "ethernet":
		return 75, 90
	case "board":
		return 70, 85
	default:
		return 70, 85
	}
}

func thermalCategoryOrder(category string) int {
	switch category {
	case "soc":
		return 1
	case "ethernet":
		return 2
	case "wifi":
		return 3
	case "board":
		return 4
	case "storage":
		return 5
	default:
		return 6
	}
}

func readTemperature(path string) (float64, bool) {
	raw := readTrimmed(path)
	if raw == "" {
		return 0, false
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, false
	}
	return normalizeTemperature(value)
}

func normalizeTemperature(value float64) (float64, bool) {
	abs := value
	if abs < 0 {
		abs = -abs
	}
	if abs > 200 {
		value /= 1000
	}
	if value < -50 || value > 200 {
		return 0, false
	}
	return value, true
}

type thermalCommandRunner func(context.Context, int, string, ...string) ([]byte, error)

func collectNDMCThermals(now time.Time) []thermalSensor {
	if !commandExists("ndmc") {
		return nil
	}
	return collectNDMCThermalsWith(now, safety.RunCommand)
}

func collectNDMCThermalsWith(now time.Time, run thermalCommandRunner) []thermalSensor {
	if run == nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	output, _ := run(ctx, 512<<10, "ndmc", "-c", "show interface")
	cancel()

	if len(output) == 0 {
		return nil
	}

	// ndmc may produce useful stdout even when the process exits non-zero or
	// the context expires while it is shutting down. Valid parsed sensors are
	// therefore authoritative; execution status only matters when no valid
	// thermal data was recovered.
	sensors := parseNDMCThermals(string(output), now)
	if len(sensors) == 0 {
		return nil
	}
	return sensors
}

func parseNDMCThermals(output string, now time.Time) []thermalSensor {
	type interfaceBlock struct {
		id         string
		ifaceType  string
		temp       float64
		hasTemp    bool
		wifiMaster bool
	}

	var out []thermalSensor
	current := interfaceBlock{}

	flush := func() {
		name := strings.TrimSpace(current.id)
		if name == "" || !current.wifiMaster || !current.hasTemp {
			return
		}

		index := trailingIndex(strings.ToLower(name), "wifimaster")
		sensor := makeThermalSensor(
			"ndmc:"+strings.ToLower(name),
			keeneticWiFiDisplayName(index),
			"wifi",
			"ndmc:show interface:"+name,
			current.temp,
			now,
		)
		sensor.Role = "wifi"
		sensor.SensorIndex = index
		out = append(out, sensor)
	}

	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.Contains(line, ":") {
			continue
		}

		parts := strings.SplitN(line, ":", 2)
		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])

		if key == "id" {
			flush()
			current = interfaceBlock{id: value}
			continue
		}
		if current.id == "" {
			continue
		}

		switch key {
		case "type":
			current.ifaceType = value
			if strings.EqualFold(value, "WifiMaster") {
				current.wifiMaster = true
			}
		case "traits":
			if strings.Contains(strings.ToLower(value), "wifimaster") {
				current.wifiMaster = true
			}
		case "temperature":
			parsed, err := strconv.ParseFloat(value, 64)
			if err != nil {
				continue
			}
			temp, ok := normalizeTemperature(parsed)
			if !ok {
				continue
			}
			current.temp = temp
			current.hasTemp = true
		}
	}
	flush()

	return out
}

func collectDebugFSThermals(now time.Time) []thermalSensor {
	root := "/sys/kernel/debug/ieee80211"
	var out []thermalSensor
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		base := strings.ToLower(info.Name())
		if !strings.Contains(base, "temp") && !strings.Contains(base, "thermal") {
			return nil
		}
		if info.Size() > 1024 {
			return nil
		}

		raw := strings.TrimSpace(string(readBytes(path)))
		fields := strings.Fields(raw)
		if len(fields) == 0 {
			return nil
		}
		for _, field := range fields {
			clean := strings.Trim(field, "°Cc:=,")
			value, parseErr := strconv.ParseFloat(clean, 64)
			if parseErr != nil {
				continue
			}
			temp, ok := normalizeTemperature(value)
			if !ok {
				continue
			}
			name := strings.TrimPrefix(path, root+"/")
			out = append(out, makeThermalSensor(
				"debugfs:"+name, "Wi-Fi · "+name, "wifi", path, temp, now,
			))
			break
		}
		return nil
	})
	return out
}

var smartTemperatureRE = regexp.MustCompile(`(?i)(?:temperature(?: sensor)?)[^0-9-]*(-?[0-9]+(?:\.[0-9]+)?)`)

func collectSmartctlThermals(now time.Time) []thermalSensor {
	if !commandExists("smartctl") {
		return nil
	}

	var devices []string
	for _, pattern := range []string{"/dev/sd?", "/dev/nvme?n1"} {
		matches, _ := filepath.Glob(pattern)
		devices = append(devices, matches...)
	}

	var out []thermalSensor
	for _, device := range devices {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		output, _ := safety.RunCommand(ctx, 256<<10, "smartctl", "-A", device)
		cancel()
		if ctx.Err() != nil || len(output) == 0 {
			continue
		}
		temp, ok := parseSmartctlTemperature(string(output))
		if !ok {
			continue
		}
		name := filepath.Base(device)
		out = append(out, makeThermalSensor(
			"smartctl:"+name, "Storage · "+name, "storage", "smartctl:"+device, temp, now,
		))
	}
	return out
}

func parseSmartctlTemperature(output string) (float64, bool) {
	sc := bufio.NewScanner(strings.NewReader(output))
	for sc.Scan() {
		line := sc.Text()
		lower := strings.ToLower(line)
		if !strings.Contains(lower, "temp") {
			continue
		}

		fields := strings.Fields(line)
		if strings.Contains(lower, "temperature_celsius") && len(fields) > 0 {
			last := strings.Trim(fields[len(fields)-1], "°Cc")
			if value, err := strconv.ParseFloat(last, 64); err == nil {
				if normalized, ok := normalizeTemperature(value); ok {
					return normalized, true
				}
			}
		}

		match := smartTemperatureRE.FindStringSubmatch(line)
		if len(match) > 1 {
			value, err := strconv.ParseFloat(match[1], 64)
			if err == nil {
				if normalized, ok := normalizeTemperature(value); ok {
					return normalized, true
				}
			}
		}
	}
	return 0, false
}

func commandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}
