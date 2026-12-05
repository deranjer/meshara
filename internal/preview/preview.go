// Package preview decodes bounded, read-only geometry and thumbnails for the browser.
package preview

import (
	"errors"
	"fmt"
	"io"
	"math"
)

const maxBytes = 96 << 20
const maxTriangles = 600000

type Scene struct {
	PrintSettings *PrintSettings `json:"printSettings,omitempty"`
	Plates        []Plate        `json:"plates"`
	Units         string         `json:"units"`
	Notice        string         `json:"notice,omitempty"`
	Cover         string         `json:"cover,omitempty"`
	ActivePlate   int            `json:"activePlate"`
}

type Plate struct {
	Name        string `json:"name"`
	Thumbnail   string `json:"thumbnail,omitempty"`
	Meshes      []Mesh `json:"meshes"`
	Placed      bool   `json:"placed,omitempty"`
	Approximate bool   `json:"approximate,omitempty"`
	CanSimplify bool   `json:"canSimplify,omitempty"`
}

type Mesh struct {
	Vertices []float32   `json:"vertices"`
	Indices  []uint32    `json:"indices,omitempty"`
	Matrix   [16]float64 `json:"matrix"`
	Color    string      `json:"color,omitempty"`
}

func Read(input io.ReaderAt, size int64, kind string) (Scene, error) {
	return read(input, size, kind, allPlates, false)
}

// ReadPlate loads the plate list and the geometry for one plate.
func ReadPlate(input io.ReaderAt, size int64, kind string, plate int) (Scene, error) {
	return read(input, size, kind, max(0, plate), false)
}

func ReadSimplifiedPlate(input io.ReaderAt, size int64, plate int) (Scene, error) {
	return read(input, size, "3mf", max(0, plate), true)
}

func HasModelThumbnail(kind string) bool {
	return kind == "3mf" || kind == "stl" || kind == "sc"
}

// ReadThumbnail prefers an embedded image before decoding geometry.
func ReadThumbnail(input io.ReaderAt, size int64, kind string) ([]byte, string, error) {
	if kind == "sc" {
		data, err := readSolidCraftThumbnail(input, size)
		if err != nil {
			return nil, "", err
		}
		return data, "image/png", nil
	}
	scene, err := read(input, size, kind, embeddedThumbnail, false)
	if err != nil {
		return nil, "", err
	}
	return Thumbnail(scene)
}

func read(input io.ReaderAt, size int64, kind string, plate int, simplified bool) (Scene, error) {
	if size < 0 || size > maxBytes {
		return Scene{}, errors.New("file exceeds preview size limit")
	}
	switch kind {
	case "3mf":
		return read3MF(input, size, plate, simplified)
	case "stl":
		return readSTL(io.NewSectionReader(input, 0, size), size)
	default:
		return Scene{}, fmt.Errorf("preview unavailable for %s", kind)
	}
}

func identity() [16]float64 {
	return [16]float64{0: 1, 5: 1, 10: 1, 15: 1}
}

func finite(x float64) bool {
	return !math.IsNaN(x) && !math.IsInf(x, 0) && math.Abs(x) < 1e12
}
