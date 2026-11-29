package preview

import (
	"archive/zip"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"strconv"
	"strings"
)

type modelRef struct {
	ID        int    `xml:"objectid,attr"`
	Path      string `xml:"path,attr"`
	Transform string `xml:"transform,attr"`
}

type modelObject struct {
	ID            int             `xml:"id,attr"`
	Property      int             `xml:"pid,attr"`
	PropertyIndex int             `xml:"pindex,attr"`
	Vertices      []modelVertex   `xml:"mesh>vertices>vertex"`
	Triangles     []modelTriangle `xml:"mesh>triangles>triangle"`
	Components    []modelRef      `xml:"components>component"`
}

type modelVertex struct {
	X float64 `xml:"x,attr"`
	Y float64 `xml:"y,attr"`
	Z float64 `xml:"z,attr"`
}

type modelTriangle struct {
	A     uint32 `xml:"v1,attr"`
	B     uint32 `xml:"v2,attr"`
	C     uint32 `xml:"v3,attr"`
	Paint string `xml:"paint_color,attr"`
}

type metadata struct {
	Key   string `xml:"key,attr"`
	Value string `xml:"value,attr"`
}

type objectSettings struct {
	ID     int        `xml:"id,attr"`
	Values []metadata `xml:"metadata"`
	Parts  []struct {
		ID      int        `xml:"id,attr"`
		Subtype string     `xml:"subtype,attr"`
		Values  []metadata `xml:"metadata"`
	} `xml:"part"`
}

type slicerSettings struct {
	Objects []objectSettings `xml:"object"`
	Plates  []struct {
		Values    []metadata `xml:"metadata"`
		Instances []struct {
			Values []metadata `xml:"metadata"`
		} `xml:"model_instance"`
	} `xml:"plate"`
}

type package3MF struct {
	files                           map[string]*zip.File
	models                          map[string]map[int]modelObject
	colors                          map[string]map[int][]string
	budget                          uint64
	triangles, vertices, placements int
	painted                         bool
	simplified                      map[meshSource]Mesh
}

const (
	allPlates = -1 - iota
	embeddedThumbnail
)

var (
	errGeometryLimit      = errors.New("3MF geometry exceeds preview limits")
	errDecompressionLimit = errors.New("3MF exceeds decompression limit")
)

func read3MF(r io.ReaderAt, size int64, selection int, simplified bool) (Scene, error) {
	z, err := zip.NewReader(r, size)
	if err != nil {
		return Scene{}, err
	}
	if len(z.File) > 4096 {
		return Scene{}, errors.New("too many 3MF archive entries")
	}
	p := package3MF{
		files: map[string]*zip.File{}, models: map[string]map[int]modelObject{},
		colors: map[string]map[int][]string{}, budget: maxBytes,
	}
	if simplified {
		p.budget = maxBytes * 2
		p.simplified = make(map[meshSource]Mesh)
	}
	for _, f := range z.File {
		if p.files[f.Name] != nil {
			return Scene{}, errors.New("duplicate 3MF path")
		}
		p.files[f.Name] = f
	}
	main, cover := "3D/3dmodel.model", ""
	if p.files["_rels/.rels"] != nil {
		var rels struct {
			Items []struct {
				Type   string `xml:"Type,attr"`
				Target string `xml:"Target,attr"`
				Mode   string `xml:"TargetMode,attr"`
			} `xml:"Relationship"`
		}
		if err := p.decode("_rels/.rels", 1<<20, &rels); err != nil {
			return Scene{}, err
		}
		for _, rel := range rels.Items {
			if rel.Mode == "External" {
				continue
			}
			if strings.HasSuffix(rel.Type, "/3dmodel") {
				main = resolve("", rel.Target)
			}
			if strings.HasSuffix(rel.Type, "/thumbnail") {
				cover = resolve("", rel.Target)
			}
		}
	}
	config := p.readProjectConfig()
	scene := Scene{Units: "mm", Plates: []Plate{}, Cover: p.image(cover), PrintSettings: config.printSettings()}
	if selection == embeddedThumbnail && scene.Cover != "" {
		return scene, nil
	}
	var settings slicerSettings
	hasLayout := p.files["Metadata/model_settings.config"] != nil
	hasPlates := hasLayout && p.decode("Metadata/model_settings.config", 8<<20, &settings) == nil &&
		len(settings.Plates) > 0 && len(settings.Plates) <= 128
	if selection == embeddedThumbnail {
		if hasPlates {
			for i, plate := range settings.Plates {
				if image := p.plateInfo(plate.Values, i).Thumbnail; image != "" {
					scene.Cover = image
					return scene, nil
				}
			}
		}
		selection = 0
	}
	build, units, err := p.model(main)
	if err != nil {
		if scene.Cover != "" {
			scene.Notice = "Geometry unavailable. Showing the embedded cover."
			return scene, nil
		}
		return Scene{}, err
	}
	scale := identity()
	scale[0], scale[5], scale[10] = units, units, units
	if hasLayout {
		if hasPlates {
			scene.ActivePlate = selection
			if scene.ActivePlate < 0 || scene.ActivePlate >= len(settings.Plates) {
				scene.ActivePlate = 0
			}
			if selection >= 0 {
				selection = scene.ActivePlate
			}
			var palette []string
			_ = json.Unmarshal(config["filament_colour"], &palette)
			plates, err := p.readPlates(main, build, scale, settings, palette, config.printableArea(), selection)
			if len(plates) > 0 {
				scene.Plates = plates
				if err != nil {
					scene.Notice = "3D preview unavailable for this plate. " + err.Error()
					if errors.Is(err, errGeometryLimit) || errors.Is(err, errDecompressionLimit) {
						scene.Notice = "This plate is too detailed for interactive 3D."
						plates[scene.ActivePlate].CanSimplify = !simplified
					}
					if plates[scene.ActivePlate].Thumbnail != "" {
						scene.Notice += " Showing the saved slicer image."
					}
				} else if simplified {
					plates[scene.ActivePlate].Approximate = true
					scene.Notice = "Simplified 3D preview. Fine details and measurements are unavailable."
				} else if p.painted {
					scene.Notice = "Showing assigned part colors. Painted surfaces may differ from the slicer."
				}
				return scene, nil
			}
			if err != nil {
				return Scene{}, err
			}
			scene.ActivePlate = 0
		}
		scene.Notice = "This slicer plate layout could not be read. Showing combined geometry when available."
	} else {
		for name := range p.files {
			if name != projectSettingsPath && strings.HasPrefix(name, "Metadata/") && (strings.HasSuffix(name, ".config") || strings.HasSuffix(name, ".gcode") || strings.Contains(strings.ToLower(name), "plate_")) {
				scene.Notice = "This slicer plate layout is unsupported. Showing combined geometry when available."
				break
			}
		}
	}
	result := Plate{Name: "Model", Meshes: []Mesh{}}
	for _, item := range build {
		if err := p.place(&result, main, item, scale, objectSettings{}, nil, 0); err != nil {
			if scene.Cover != "" {
				scene.Notice = err.Error()
				return scene, nil
			}
			return Scene{}, err
		}
	}
	if len(result.Meshes) > 0 {
		scene.Plates = append(scene.Plates, result)
	}
	if len(result.Meshes) == 0 && scene.Notice == "" {
		scene.Notice = "No preview geometry was found."
	}
	return scene, nil
}

func (p *package3MF) load(name string, limit uint64) ([]byte, error) {
	entry := p.files[name]
	if entry == nil {
		return nil, fmt.Errorf("missing 3MF entry: %s", name)
	}
	n := entry.UncompressedSize64
	if n > limit || n > p.budget {
		return nil, errDecompressionLimit
	}
	p.budget -= n
	r, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, int64(n)+1))
	if err == nil && uint64(len(data)) != n {
		return nil, errors.New("3MF entry size does not match archive")
	}
	return data, err
}

func (p *package3MF) decode(name string, limit uint64, out any) error {
	data, err := p.load(name, limit)
	if err != nil {
		return err
	}
	return xml.Unmarshal(data, out)
}

func (p *package3MF) image(name string) string {
	data, err := p.load(name, 2<<20)
	if err != nil {
		return ""
	}
	if len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n" {
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
	}
	if len(data) >= 3 && string(data[:3]) == "\xff\xd8\xff" {
		return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)
	}
	return ""
}

func (p *package3MF) model(name string) ([]modelRef, float64, error) {
	type colorGroup struct {
		ID    int `xml:"id,attr"`
		Bases []struct {
			Color string `xml:"displaycolor,attr"`
		} `xml:"base"`
		Colors []struct {
			Color string `xml:"color,attr"`
		} `xml:"color"`
	}
	var doc struct {
		Unit        string        `xml:"unit,attr"`
		Objects     []modelObject `xml:"resources>object"`
		Build       []modelRef    `xml:"build>item"`
		Materials   []colorGroup  `xml:"resources>basematerials"`
		ColorGroups []colorGroup  `xml:"resources>colorgroup"`
	}
	if err := p.decode(name, maxBytes, &doc); err != nil {
		return nil, 0, err
	}
	objects := map[int]modelObject{}
	for _, obj := range doc.Objects {
		if obj.ID < 1 || objects[obj.ID].ID != 0 {
			return nil, 0, errors.New("invalid 3MF object id")
		}
		objects[obj.ID] = obj
	}
	p.models[name] = objects
	p.colors[name] = make(map[int][]string)
	for _, group := range append(doc.Materials, doc.ColorGroups...) {
		for _, base := range group.Bases {
			p.colors[name][group.ID] = append(p.colors[name][group.ID], base.Color)
		}
		for _, color := range group.Colors {
			p.colors[name][group.ID] = append(p.colors[name][group.ID], color.Color)
		}
	}
	scale, ok := map[string]float64{"": 1, "millimeter": 1, "micron": 0.001, "centimeter": 10, "inch": 25.4, "foot": 304.8, "meter": 1000}[doc.Unit]
	if !ok {
		return nil, 0, errors.New("invalid 3MF unit")
	}
	return doc.Build, scale, nil
}

func resolve(base, target string) string {
	if strings.HasPrefix(target, "/") {
		return strings.TrimPrefix(path.Clean(target), "/")
	}
	return path.Join(base, target)
}

func value(values []metadata, key string) string {
	for _, entry := range values {
		if entry.Key == key {
			return entry.Value
		}
	}
	return ""
}

func (p *package3MF) plateInfo(meta []metadata, index int) Plate {
	number := value(meta, "plater_id")
	if number == "" {
		number = strconv.Itoa(index + 1)
	}
	name := value(meta, "plater_name")
	if name == "" {
		name = "Plate " + number
	}
	thumbnail := value(meta, "thumbnail_file")
	if thumbnail == "" {
		thumbnail = "Metadata/plate_" + number + ".png"
	}
	return Plate{Name: name, Thumbnail: p.image(resolve("", thumbnail)), Meshes: []Mesh{}, Placed: true}
}

func (p *package3MF) readPlates(main string, build []modelRef, scale [16]float64, settings slicerSettings, colors []string, area *printableArea, selection int) ([]Plate, error) {
	instances := map[int][]modelRef{}
	for _, item := range build {
		instances[item.ID] = append(instances[item.ID], item)
	}
	objects := map[int]objectSettings{}
	for _, obj := range settings.Objects {
		objects[obj.ID] = obj
	}
	plans := make([][]modelRef, len(settings.Plates))
	used := map[[2]int]bool{}
	for i, plate := range settings.Plates {
		for _, instance := range plate.Instances {
			id, idErr := strconv.Atoi(value(instance.Values, "object_id"))
			index, indexErr := strconv.Atoi(value(instance.Values, "instance_id"))
			key := [2]int{id, index}
			if idErr != nil || indexErr != nil || index < 0 || index >= len(instances[id]) || used[key] {
				return nil, nil
			}
			used[key] = true
			plans[i] = append(plans[i], instances[id][index])
		}
	}
	plates := make([]Plate, len(plans))
	columns := int(math.Ceil(math.Sqrt(float64(len(plans)))))
	for i, plate := range settings.Plates {
		plates[i] = p.plateInfo(plate.Values, i)
	}
	for i, plan := range plans {
		if selection != allPlates && selection != i {
			continue
		}
		parent := scale
		if area != nil {
			slot := i
			if number, err := strconv.Atoi(value(settings.Plates[i].Values, "plater_id")); err == nil && number > 0 && number <= len(plans) {
				slot = number - 1
			}
			// Slicer projects lay out multiple beds in a grid with a 20% gap.
			// Remove that grid offset in millimeters before displaying an individual plate.
			const stride = 1.2
			parent[12] = -area.minX - float64(slot%columns)*area.width*stride
			parent[13] = -area.minY + float64(slot/columns)*area.depth*stride
		}
		for _, item := range plan {
			if err := p.place(&plates[i], main, item, parent, objects[item.ID], colors, 0); err != nil {
				if selection == allPlates {
					return nil, err
				}
				plates[i].Meshes = []Mesh{}
				return plates, err
			}
		}
	}
	return plates, nil
}

func (p *package3MF) place(plate *Plate, file string, item modelRef, parent [16]float64, settings objectSettings, colors []string, depth int) error {
	p.placements++
	if depth > 32 || p.placements > 15000 {
		return errors.New("3MF component tree exceeds preview limits")
	}
	if item.Path != "" {
		file = resolve(path.Dir(file), item.Path)
	}
	if p.models[file] == nil {
		if _, _, err := p.model(file); err != nil {
			return err
		}
	}
	obj, ok := p.models[file][item.ID]
	if !ok {
		return fmt.Errorf("missing 3MF object %d", item.ID)
	}
	matrix, err := transform(item.Transform)
	if err != nil {
		return err
	}
	matrix = multiply(parent, matrix)
	for _, n := range matrix {
		if !finite(n) {
			return errors.New("3MF transform out of range")
		}
	}
	for _, component := range obj.Components {
		if err := p.place(plate, file, component, matrix, settings, colors, depth+1); err != nil {
			return err
		}
	}
	if len(obj.Triangles) == 0 {
		return nil
	}
	filament := value(settings.Values, "extruder")
	for _, part := range settings.Parts {
		if part.ID != obj.ID {
			continue
		}
		if part.Subtype != "" && part.Subtype != "normal_part" {
			return nil
		}
		if id := value(part.Values, "extruder"); id != "" && id != "0" {
			filament = id
		}
		break
	}
	mesh := Mesh{}
	if p.simplified != nil && len(obj.Triangles) > simplifiedMeshTriangles {
		source := meshSource{file, obj.ID}
		var ok bool
		mesh, ok = p.simplified[source]
		if !ok {
			mesh, err = simplifyMesh(obj)
			if err != nil {
				return err
			}
			p.simplified[source] = mesh
		}
	}
	usingSimplifiedMesh := len(mesh.Indices) != 0
	triangleCount, vertexCount := len(obj.Triangles), len(obj.Vertices)
	if usingSimplifiedMesh {
		triangleCount, vertexCount = len(mesh.Indices)/3, len(mesh.Vertices)/3
	}
	p.triangles += triangleCount
	p.vertices += vertexCount
	if p.triangles > maxTriangles || p.vertices > maxTriangles*3 {
		return errGeometryLimit
	}
	number, _ := strconv.Atoi(filament)
	if number == 0 {
		number = 1
	}
	mesh.Matrix = matrix
	materials := p.colors[file][obj.Property]
	if obj.PropertyIndex >= 0 && obj.PropertyIndex < len(materials) {
		color := materials[obj.PropertyIndex]
		if len(color) == 9 {
			color = color[:7]
		}
		if validColor(color) {
			mesh.Color = color
		}
	}
	if number > 0 && number <= len(colors) && validColor(colors[number-1]) {
		mesh.Color = colors[number-1]
	}
	if usingSimplifiedMesh {
		plate.Meshes = append(plate.Meshes, mesh)
		return nil
	}
	mesh.Vertices = make([]float32, 0, len(obj.Vertices)*3)
	mesh.Indices = make([]uint32, 0, len(obj.Triangles)*3)
	for _, v := range obj.Vertices {
		if !finite(v.X) || !finite(v.Y) || !finite(v.Z) {
			return errors.New("invalid 3MF vertex")
		}
		mesh.Vertices = append(mesh.Vertices, float32(v.X), float32(v.Y), float32(v.Z))
	}
	for _, t := range obj.Triangles {
		if int(t.A) >= len(obj.Vertices) || int(t.B) >= len(obj.Vertices) || int(t.C) >= len(obj.Vertices) {
			return errors.New("invalid 3MF triangle index")
		}
		p.painted = p.painted || t.Paint != ""
		mesh.Indices = append(mesh.Indices, t.A, t.B, t.C)
	}
	plate.Meshes = append(plate.Meshes, mesh)
	return nil
}

func validColor(value string) bool {
	if len(value) != 7 || value[0] != '#' {
		return false
	}
	_, err := strconv.ParseUint(value[1:], 16, 24)
	return err == nil
}

func transform(raw string) ([16]float64, error) {
	m := identity()
	if raw == "" {
		return m, nil
	}
	parts := strings.Fields(raw)
	if len(parts) != 12 {
		return m, errors.New("invalid 3MF transform")
	}
	for i, part := range parts {
		n, err := strconv.ParseFloat(part, 64)
		if err != nil || !finite(n) {
			return m, errors.New("invalid 3MF transform")
		}
		m[(i/3)*4+i%3] = n
	}
	return m, nil
}

func multiply(a, b [16]float64) (out [16]float64) {
	for column := 0; column < 4; column++ {
		for row := 0; row < 4; row++ {
			for k := 0; k < 4; k++ {
				out[column*4+row] += a[k*4+row] * b[column*4+k]
			}
		}
	}
	return
}
