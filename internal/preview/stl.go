package preview

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
)

func readSTL(r io.ReadSeeker, size int64) (Scene, error) {
	var header [84]byte
	_, err := io.ReadFull(r, header[:])
	count := binary.LittleEndian.Uint32(header[80:])
	vertices := []float32{}
	if err == nil && int64(count)*50+84 == size {
		if count > maxTriangles {
			return Scene{}, errors.New("STL exceeds triangle limit")
		}
		vertices = make([]float32, 0, 9*int(count))
		var facet [50]byte
		for i := uint32(0); i < count; i++ {
			if _, err := io.ReadFull(r, facet[:]); err != nil {
				return Scene{}, err
			}
			for j := 12; j < 48; j += 4 {
				n := math.Float32frombits(binary.LittleEndian.Uint32(facet[j:]))
				if !finite(float64(n)) {
					return Scene{}, errors.New("invalid STL coordinate")
				}
				vertices = append(vertices, n)
			}
		}
	} else {
		if _, err := r.Seek(0, io.SeekStart); err != nil {
			return Scene{}, err
		}
		scanner := bufio.NewScanner(r)
		state, inFacet := "", 0
		for scanner.Scan() {
			fields := strings.Fields(scanner.Text())
			if len(fields) == 0 {
				continue
			}
			word := strings.ToLower(fields[0])
			switch {
			case state == "" && word == "solid":
				state = "solid"
			case state == "solid" && word == "facet":
				state = "facet"
			case state == "facet" && word == "outer" && len(fields) == 2 && strings.EqualFold(fields[1], "loop"):
				state = "loop"
			case state == "loop" && word == "vertex" && len(fields) == 4 && inFacet < 3:
				for _, field := range fields[1:] {
					n, err := strconv.ParseFloat(field, 32)
					if err != nil || !finite(n) {
						return Scene{}, errors.New("invalid STL coordinate")
					}
					vertices = append(vertices, float32(n))
				}
				inFacet++
				if len(vertices) > 9*maxTriangles {
					return Scene{}, errors.New("STL exceeds triangle limit")
				}
			case state == "loop" && word == "endloop" && inFacet == 3:
				state = "endloop"
			case state == "endloop" && word == "endfacet":
				state, inFacet = "solid", 0
			case state == "solid" && word == "endsolid":
				state = "done"
			default:
				return Scene{}, errors.New("invalid ASCII STL")
			}
		}
		if err := scanner.Err(); err != nil {
			return Scene{}, err
		}
		if state != "done" {
			return Scene{}, errors.New("incomplete ASCII STL")
		}
	}
	if len(vertices) == 0 {
		return Scene{}, errors.New("STL contains no triangles")
	}
	return Scene{Units: "mm (assumed)", Plates: []Plate{{Name: "Model", Meshes: []Mesh{{Vertices: vertices, Matrix: identity()}}}}}, nil
}
