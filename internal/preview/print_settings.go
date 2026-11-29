package preview

import (
	"archive/zip"
	"encoding/json"
	"io"
	"math"
	"strconv"
	"strings"
)

const projectSettingsPath = "Metadata/project_settings.config"

// ReadPrintSettings reads the slicer configuration without loading plate geometry.
func ReadPrintSettings(input io.ReaderAt, size int64) *PrintSettings {
	if size < 0 || size > maxBytes {
		return nil
	}
	archive, err := zip.NewReader(input, size)
	if err != nil || len(archive.File) > 4096 {
		return nil
	}
	p := package3MF{files: make(map[string]*zip.File), budget: 8 << 20}
	for _, entry := range archive.File {
		if entry.Name == projectSettingsPath {
			if p.files[entry.Name] != nil {
				return nil
			}
			p.files[entry.Name] = entry
		}
	}
	return p.readProjectConfig().printSettings()
}

type PrintSettings struct {
	Printer          string             `json:"printer,omitempty"`
	Process          string             `json:"process,omitempty"`
	NozzleDiameters  []float64          `json:"nozzleDiameters,omitempty"`
	LayerHeight      *float64           `json:"layerHeight,omitempty"`
	FirstLayerHeight *float64           `json:"firstLayerHeight,omitempty"`
	Infill           *float64           `json:"infill,omitempty"`
	InfillPattern    string             `json:"infillPattern,omitempty"`
	Supports         *bool              `json:"supports,omitempty"`
	SupportType      string             `json:"supportType,omitempty"`
	BedType          string             `json:"bedType,omitempty"`
	Filaments        []FilamentSettings `json:"filaments,omitempty"`
}

type FilamentSettings struct {
	Slot        int      `json:"slot"`
	Profile     string   `json:"profile,omitempty"`
	Material    string   `json:"material,omitempty"`
	Color       string   `json:"color,omitempty"`
	Nozzle      *float64 `json:"nozzle,omitempty"`
	FirstNozzle *float64 `json:"firstNozzle,omitempty"`
	Bed         *float64 `json:"bed,omitempty"`
	FirstBed    *float64 `json:"firstBed,omitempty"`
}

type projectConfig map[string]json.RawMessage

type printableArea struct {
	minX, minY   float64
	width, depth float64
}

func (config projectConfig) printableArea() *printableArea {
	var corners []string
	if err := json.Unmarshal(config["printable_area"], &corners); err != nil || len(corners) < 3 {
		return nil
	}
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, corner := range corners {
		x, y, ok := strings.Cut(corner, "x")
		if !ok {
			return nil
		}
		px, xErr := strconv.ParseFloat(strings.TrimSpace(x), 64)
		py, yErr := strconv.ParseFloat(strings.TrimSpace(y), 64)
		if xErr != nil || yErr != nil || !finite(px) || !finite(py) {
			return nil
		}
		minX, minY = min(minX, px), min(minY, py)
		maxX, maxY = max(maxX, px), max(maxY, py)
	}
	width, depth := maxX-minX, maxY-minY
	if width <= 0 || depth <= 0 || !finite(width) || !finite(depth) {
		return nil
	}
	return &printableArea{minX: minX, minY: minY, width: width, depth: depth}
}

func (p *package3MF) readProjectConfig() projectConfig {
	data, err := p.load(projectSettingsPath, 8<<20)
	if err != nil {
		return nil
	}
	var config projectConfig
	if json.Unmarshal(data, &config) != nil {
		return nil
	}
	return config
}

func (config projectConfig) values(key string) []string {
	raw := config[key]
	if len(raw) == 0 {
		return nil
	}
	var items []json.RawMessage
	if raw[0] == '[' {
		if json.Unmarshal(raw, &items) != nil {
			return nil
		}
	} else {
		items = []json.RawMessage{raw}
	}
	values := make([]string, min(len(items), 32))
	for i, item := range items[:len(values)] {
		var value string
		if len(item) == 0 {
			continue
		}
		switch item[0] {
		case '"':
			_ = json.Unmarshal(item, &value)
		case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 't', 'f':
			value = string(item)
		}
		value = strings.TrimSpace(value)
		if len(value) <= 250 {
			values[i] = value
		}
	}
	return values
}

func at(values []string, index int) string {
	if index < len(values) {
		return values[index]
	}
	return ""
}

func settingNumber(value string, minimum, maximum float64) *float64 {
	number, err := strconv.ParseFloat(value, 64)
	if err != nil || !finite(number) || number < minimum || number > maximum {
		return nil
	}
	return &number
}

func (config projectConfig) printSettings() *PrintSettings {
	text := func(key string) string { return at(config.values(key), 0) }
	printer := text("printer_settings_id")
	if printer == "" {
		printer = text("printer_model")
	}
	settings := &PrintSettings{
		Printer: printer, Process: text("print_settings_id"),
		LayerHeight:      settingNumber(text("layer_height"), 0.001, 20),
		FirstLayerHeight: settingNumber(text("initial_layer_print_height"), 0.001, 20),
		Infill:           settingNumber(strings.TrimSpace(strings.TrimSuffix(text("sparse_infill_density"), "%")), 0, 100),
		InfillPattern:    text("sparse_infill_pattern"), BedType: text("curr_bed_type"),
	}
	if supports, err := strconv.ParseBool(text("enable_support")); err == nil {
		settings.Supports = &supports
		if supports {
			settings.SupportType = text("support_type")
		}
	}
	for _, value := range config.values("nozzle_diameter") {
		if size := settingNumber(value, 0.001, 20); size != nil {
			settings.NozzleDiameters = append(settings.NozzleDiameters, *size)
		}
	}
	settings.Filaments = config.filaments(settings.BedType)
	if settings.Printer == "" && settings.Process == "" && len(settings.NozzleDiameters) == 0 &&
		settings.LayerHeight == nil && settings.FirstLayerHeight == nil && settings.Infill == nil &&
		settings.InfillPattern == "" && settings.Supports == nil && settings.BedType == "" && len(settings.Filaments) == 0 {
		return nil
	}
	return settings
}

func (config projectConfig) filaments(bedType string) []FilamentSettings {
	profiles, materials, colors := config.values("filament_settings_id"), config.values("filament_type"), config.values("filament_colour")
	nozzles, firstNozzles := config.values("nozzle_temperature"), config.values("nozzle_temperature_initial_layer")
	bedKey := map[string]string{
		"cool plate": "cool_plate_temp", "cool_plate": "cool_plate_temp",
		"engineering plate": "eng_plate_temp", "eng_plate": "eng_plate_temp",
		"high temp plate": "hot_plate_temp", "hot_plate": "hot_plate_temp",
		"smooth pei plate":   "hot_plate_temp",
		"textured pei plate": "textured_plate_temp", "textured_plate": "textured_plate_temp",
		"cool plate supertack": "supertack_plate_temp", "supertack_plate": "supertack_plate_temp",
	}[strings.ToLower(bedType)]
	if bedKey == "" {
		bedKey = "bed_temperature"
	}
	beds, firstBeds := config.values(bedKey), config.values(bedKey+"_initial_layer")
	var filaments []FilamentSettings
	for i := range max(len(profiles), len(materials), len(colors), len(nozzles), len(firstNozzles), len(beds), len(firstBeds)) {
		filament := FilamentSettings{
			Slot: i + 1, Profile: at(profiles, i), Material: at(materials, i),
			Nozzle: settingNumber(at(nozzles, i), 0, 1000), FirstNozzle: settingNumber(at(firstNozzles, i), 0, 1000),
			Bed: settingNumber(at(beds, i), 0, 1000), FirstBed: settingNumber(at(firstBeds, i), 0, 1000),
		}
		if color := at(colors, i); validColor(color) {
			filament.Color = color
		}
		if filament.Profile != "" || filament.Material != "" || filament.Color != "" ||
			filament.Nozzle != nil || filament.FirstNozzle != nil || filament.Bed != nil || filament.FirstBed != nil {
			filaments = append(filaments, filament)
		}
	}
	return filaments
}
