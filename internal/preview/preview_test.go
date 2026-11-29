package preview

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"image/png"
	"math"
	"strings"
	"testing"
)

func TestReadPrintSettingsWithoutGeometry(t *testing.T) {
	data := makeArchive(t, map[string]string{
		projectSettingsPath: `{"printer_model":"Elegoo Centauri Carbon","layer_height":"0.2"}`,
	})
	settings := ReadPrintSettings(bytes.NewReader(data), int64(len(data)))
	if settings == nil || settings.Printer != "Elegoo Centauri Carbon" || settings.LayerHeight == nil || *settings.LayerHeight != 0.2 {
		t.Fatalf("unexpected settings snapshot: %+v", settings)
	}
}

func TestGeneratedThumbnail(t *testing.T) {
	data := makeArchive(t, map[string]string{
		"3D/3dmodel.model": `<model><resources>` + triangleModel + `</resources><build><item objectid="1"/></build></model>`,
	})
	scene, err := Read(bytes.NewReader(data), int64(len(data)), "3mf")
	if err != nil {
		t.Fatal(err)
	}
	thumbnail, contentType, err := Thumbnail(scene)
	if err != nil || contentType != "image/png" {
		t.Fatalf("thumbnail failed: %s %v", contentType, err)
	}
	decoded, err := png.Decode(bytes.NewReader(thumbnail))
	if err != nil {
		t.Fatal(err)
	}
	for y := range decoded.Bounds().Dy() {
		for x := range decoded.Bounds().Dx() {
			if _, _, _, alpha := decoded.At(x, y).RGBA(); alpha != 0 {
				return
			}
		}
	}
	t.Fatal("rendered thumbnail is empty")
}

const triangleModel = `<object id="1"><mesh><vertices>
  <vertex x="0" y="0" z="0"/><vertex x="1" y="0" z="0"/><vertex x="0" y="1" z="0"/>
  </vertices><triangles><triangle v1="0" v2="1" v3="2"/></triangles></mesh></object>`

func makeArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for path, data := range files {
		f, err := z.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestProjectPrintSettings(t *testing.T) {
	const model = `<model><resources>` + triangleModel + `</resources><build><item objectid="1"/></build></model>`
	const config = `{
		"printer_settings_id":"Elegoo Centauri Carbon 0.4 nozzle","print_settings_id":"0.20mm Standard",
		"nozzle_diameter":["0.4"],"layer_height":"0.2","initial_layer_print_height":0.25,
		"sparse_infill_density":"0%","sparse_infill_pattern":"gyroid","enable_support":false,
		"curr_bed_type":"Textured PEI Plate",
		"filament_settings_id":["Generic PLA",null,"Generic PETG"],"filament_type":["PLA",null,"PETG"],
		"filament_colour":["#ffaa00",null,"#22aaff"],"nozzle_temperature":[215,null,"245"],
		"nozzle_temperature_initial_layer":["220",null,"250"],
		"textured_plate_temp":["60",null,0],"textured_plate_temp_initial_layer":[65,null,"75"],
		"hot_plate_temp":[100],"machine_start_gcode":"example"
	}`
	for _, input := range []string{config, "{ truncated", `{"machine_start_gcode":"example"}`, ""} {
		files := map[string]string{"3D/3dmodel.model": model}
		if input != "" {
			files[projectSettingsPath] = input
		}
		data := makeArchive(t, files)
		scene, err := Read(bytes.NewReader(data), int64(len(data)), "3mf")
		if err != nil || len(scene.Plates) != 1 || len(scene.Plates[0].Meshes) != 1 || scene.Notice != "" {
			t.Fatalf("unexpected preview: %+v, %v", scene, err)
		}
		settings := scene.PrintSettings
		if input != config {
			if settings != nil {
				t.Fatalf("unexpected settings: %+v", settings)
			}
			continue
		}
		if settings == nil || settings.Printer != "Elegoo Centauri Carbon 0.4 nozzle" ||
			len(settings.NozzleDiameters) != 1 || settings.NozzleDiameters[0] != 0.4 ||
			settings.LayerHeight == nil || *settings.LayerHeight != 0.2 || *settings.FirstLayerHeight != 0.25 ||
			settings.Infill == nil || *settings.Infill != 0 || settings.Supports == nil || *settings.Supports {
			t.Fatalf("unexpected settings: %+v", settings)
		}
		if len(settings.Filaments) != 2 || settings.Filaments[0].Slot != 1 || settings.Filaments[1].Slot != 3 {
			t.Fatalf("unexpected filament slots: %+v", settings.Filaments)
		}
		first, third := settings.Filaments[0], settings.Filaments[1]
		if first.Bed == nil || *first.Bed != 60 || first.FirstBed == nil || *first.FirstBed != 65 ||
			first.FirstNozzle == nil || *first.FirstNozzle != 220 || third.Nozzle == nil || *third.Nozzle != 245 ||
			third.Bed == nil || *third.Bed != 0 || third.Color != "#22aaff" {
			t.Fatalf("unexpected filament settings: %+v", settings.Filaments)
		}
	}
}

func TestPlateMembershipAndTransforms(t *testing.T) {
	data := makeArchive(t, map[string]string{
		"3D/3dmodel.model": `<model xmlns:p="http://schemas.microsoft.com/3dmanufacturing/production/2015/06"><resources>
		  <object id="9"><components><component objectid="1" p:path="/3D/Objects/part.model"
		  transform="1 0 0 0 1 0 0 0 1 2 0 0"/></components></object>
		  </resources><build><item objectid="9" transform="0 1 0 -1 0 0 0 0 1 10 20 0"/>
		  <item objectid="9" transform="1 0 0 0 1 0 0 0 1 110 80 1"/></build></model>`,
		"3D/Objects/part.model": `<model><resources>` + triangleModel + `</resources></model>`,
		"Metadata/model_settings.config": `<config>
		  <object id="9"><metadata key="extruder" value="1"/><part id="1" subtype="normal_part"><metadata key="extruder" value="2"/></part></object>
		  <plate><metadata key="plater_id" value="2"/><metadata key="plater_name" value="Backing"/>
		    <model_instance><metadata key="object_id" value="9"/><metadata key="instance_id" value="1"/></model_instance></plate>
		  <plate><metadata key="plater_id" value="1"/>
		    <model_instance><metadata key="object_id" value="9"/><metadata key="instance_id" value="0"/></model_instance></plate>
		</config>`,
		"Metadata/project_settings.config": `{"filament_colour":["#332211","#aabbcc"]}`,
		"Metadata/plate_2.png":             "\x89PNG\r\n\x1a\n",
	})
	scene, err := Read(bytes.NewReader(data), int64(len(data)), "3mf")
	if err != nil {
		t.Fatal(err)
	}
	if len(scene.Plates) != 2 || scene.Plates[0].Name != "Backing" || scene.Plates[1].Name != "Plate 1" {
		t.Fatalf("unexpected plates: %#v", scene.Plates)
	}
	if scene.Plates[0].Thumbnail == "" {
		t.Fatal("missing embedded thumbnail")
	}
	for _, plate := range scene.Plates {
		if len(plate.Meshes) != 1 || plate.Meshes[0].Color != "#aabbcc" {
			t.Fatalf("wrong plate instances or color: %#v", plate.Meshes)
		}
	}
	first, second := scene.Plates[0].Meshes[0].Matrix, scene.Plates[1].Meshes[0].Matrix
	if first[12] != 112 || first[13] != 80 || first[14] != 1 ||
		second[12] != 10 || second[13] != 22 || second[0] != 0 || second[1] != 1 || second[4] != -1 {
		t.Fatalf("wrong transforms: %v, %v", first, second)
	}
}

func TestSlicerPlateCoordinatesAreLocalToTheBed(t *testing.T) {
	var build, layout strings.Builder
	// A five-plate project uses three columns. The centered, rectangular
	// printable area is in millimeters while the model transforms use centimeters.
	for i := range 5 {
		x, y := -6.8+float64(i%3)*24, -1.5-float64(i/3)*18
		fmt.Fprintf(&build, `<item objectid="1" transform="0 1 0 -1 0 0 0 0 1 %g %g 0.4"/>`, x, y)
		fmt.Fprintf(&layout, `<plate><metadata key="plater_id" value="%d"/><model_instance>
		  <metadata key="object_id" value="1"/><metadata key="instance_id" value="%d"/>
		  </model_instance></plate>`, i+1, i)
	}
	data := makeArchive(t, map[string]string{
		"3D/3dmodel.model":                 `<model unit="centimeter"><resources>` + triangleModel + `</resources><build>` + build.String() + `</build></model>`,
		"Metadata/model_settings.config":   `<config>` + layout.String() + `</config>`,
		"Metadata/project_settings.config": `{"printable_area":["-100x-75","100x-75","100x75","-100x75"]}`,
	})
	for i := range 5 {
		scene, err := ReadPlate(bytes.NewReader(data), int64(len(data)), "3mf", i)
		if err != nil || len(scene.Plates) != 5 || len(scene.Plates[i].Meshes) != 1 {
			t.Fatalf("plate %d did not load: %v", i+1, err)
		}
		m := scene.Plates[i].Meshes[0].Matrix
		if math.Abs(m[12]-32) > 1e-8 || math.Abs(m[13]-60) > 1e-8 || m[14] != 4 || m[1] != 10 || m[4] != -10 {
			t.Fatalf("plate %d has wrong local placement: %v", i+1, m)
		}
	}
}

func TestPreviewLoadsOnlySelectedPlate(t *testing.T) {
	image := "\x89PNG\r\n\x1a\n"
	data := makeArchive(t, map[string]string{
		"3D/3dmodel.model": `<model xmlns:p="http://schemas.microsoft.com/3dmanufacturing/production/2015/06"><resources>` + triangleModel + `
		  <object id="2"><components><component objectid="1" p:path="/3D/Objects/unavailable.model"/></components></object>
		  </resources><build><item objectid="2"/><item objectid="1"/></build></model>`,
		"Metadata/model_settings.config": `<config>
		  <plate><model_instance><metadata key="object_id" value="2"/><metadata key="instance_id" value="0"/></model_instance></plate>
		  <plate><model_instance><metadata key="object_id" value="1"/><metadata key="instance_id" value="0"/></model_instance></plate>
		  </config>`,
		"Metadata/plate_1.png": image,
	})
	reader := bytes.NewReader(data)
	fallback, err := ReadPlate(reader, reader.Size(), "3mf", 0)
	if err != nil || fallback.ActivePlate != 0 || len(fallback.Plates) != 2 ||
		fallback.Notice == "" || fallback.Plates[0].Thumbnail == "" || len(fallback.Plates[0].Meshes) != 0 {
		t.Fatalf("unavailable first plate did not fall back to its image: %+v, %v", fallback, err)
	}
	scene, err := ReadPlate(reader, reader.Size(), "3mf", 1)
	if err != nil || scene.ActivePlate != 1 || len(scene.Plates) != 2 || scene.Notice != "" ||
		len(scene.Plates[0].Meshes) != 0 || len(scene.Plates[1].Meshes) != 1 {
		t.Fatalf("second plate did not load independently: %+v, %v", scene, err)
	}
	thumbnail, kind, err := ReadThumbnail(reader, reader.Size(), "3mf")
	if err != nil || kind != "image/png" || string(thumbnail) != image {
		t.Fatalf("could not read the embedded thumbnail: %q, %v", kind, err)
	}
}

func TestPlainAndUnknownLayouts(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		files := map[string]string{
			"_rels/.rels": `<Relationships><Relationship Type="http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel" Target="/Models/design.model"/></Relationships>`,
			"Models/design.model": `<model unit="inch"><resources><basematerials id="2"><base name="Blue" displaycolor="#2A60CAFF"/></basematerials>` +
				strings.Replace(triangleModel, `id="1"`, `id="1" pid="2" pindex="0"`, 1) +
				`</resources><build><item objectid="1"/></build></model>`,
		}
		if unknown {
			files["Metadata/plate_99.config"] = "slicer data"
		}
		data := makeArchive(t, files)
		scene, err := Read(bytes.NewReader(data), int64(len(data)), "3mf")
		if err != nil {
			t.Fatal(err)
		}
		if len(scene.Plates) != 1 || (scene.Notice != "") != unknown ||
			len(scene.Plates[0].Meshes) != 1 || scene.Plates[0].Meshes[0].Matrix[0] != 25.4 ||
			scene.Plates[0].Meshes[0].Color != "#2A60CA" {
			t.Fatalf("unexpected scene: %#v", scene)
		}
	}
}

func TestSTLFormats(t *testing.T) {
	binarySTL := make([]byte, 134)
	copy(binarySTL, "solid binary")
	binary.LittleEndian.PutUint32(binarySTL[80:], 1)
	binary.LittleEndian.PutUint32(binarySTL[84+24:], math.Float32bits(1))
	binary.LittleEndian.PutUint32(binarySTL[84+40:], math.Float32bits(1))
	asciiSTL := []byte("solid m\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid m\n")
	for _, data := range [][]byte{binarySTL, asciiSTL} {
		scene, err := Read(bytes.NewReader(data), int64(len(data)), "stl")
		if err != nil {
			t.Fatal(err)
		}
		got := scene.Plates[0].Meshes[0].Vertices
		if scene.Units != "mm (assumed)" || len(got) != 9 || got[3] != 1 || got[7] != 1 {
			t.Fatalf("invalid STL: %#v", scene)
		}
	}
}
