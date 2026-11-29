package preview

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
	"strings"
)

type viewPoint struct{ x, y, z float64 }

// Thumbnail uses the saved preview when present and renders an orthographic view otherwise.
func Thumbnail(scene Scene) ([]byte, string, error) {
	for _, candidate := range append([]string{scene.Cover}, plateThumbnails(scene.Plates)...) {
		header, body, ok := strings.Cut(candidate, ";base64,")
		switch header {
		case "data:image/png", "data:image/jpeg":
			if ok {
				if data, err := base64.StdEncoding.DecodeString(body); err == nil {
					return data, strings.TrimPrefix(header, "data:"), nil
				}
			}
		}
	}
	for _, plate := range scene.Plates {
		if len(plate.Meshes) > 0 {
			var output bytes.Buffer
			if err := png.Encode(&output, renderThumbnail(plate)); err != nil {
				return nil, "", err
			}
			return output.Bytes(), "image/png", nil
		}
	}
	return nil, "", errors.New("No thumbnail available")
}

func plateThumbnails(plates []Plate) []string {
	thumbnails := make([]string, 0, len(plates))
	for _, plate := range plates {
		thumbnails = append(thumbnails, plate.Thumbnail)
	}
	return thumbnails
}

func renderThumbnail(plate Plate) *image.NRGBA {
	const width, height, padding = 240, 160, 12
	output := image.NewNRGBA(image.Rect(0, 0, width, height))
	points := make([][]viewPoint, len(plate.Meshes))
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for i, mesh := range plate.Meshes {
		m := mesh.Matrix
		projected := make([]viewPoint, len(mesh.Vertices)/3)
		for j := range projected {
			x, y, z := float64(mesh.Vertices[3*j]), float64(mesh.Vertices[3*j+1]), float64(mesh.Vertices[3*j+2])
			a, b, c := m[0]*x+m[4]*y+m[8]*z+m[12], m[1]*x+m[5]*y+m[9]*z+m[13], m[2]*x+m[6]*y+m[10]*z+m[14]
			p := viewPoint{a + b, 0.5*(a-b) - 1.15*c, 0.8*(a-b) + 0.7*c}
			projected[j] = p
			minX, minY = min(minX, p.x), min(minY, p.y)
			maxX, maxY = max(maxX, p.x), max(maxY, p.y)
		}
		points[i] = projected
	}
	scale := min((width-2*padding)/max(0.001, maxX-minX), (height-2*padding)/max(0.001, maxY-minY))
	depth := make([]float64, width*height)
	for i := range depth {
		depth[i] = math.Inf(-1)
	}
	const maxSamples = 12_000_000
	samples := 0
	for i, mesh := range plate.Meshes {
		projected := points[i]
		for j, p := range projected {
			projected[j] = viewPoint{width/2 + (p.x-(minX+maxX)/2)*scale, height/2 + (p.y-(minY+maxY)/2)*scale, p.z * scale}
		}
		count := len(projected)
		if len(mesh.Indices) > 0 {
			count = len(mesh.Indices)
		}
		for j := 0; j+2 < count && samples < maxSamples; j += 3 {
			a, b, c := j, j+1, j+2
			if len(mesh.Indices) > 0 {
				a, b, c = int(mesh.Indices[j]), int(mesh.Indices[j+1]), int(mesh.Indices[j+2])
			}
			if a < len(projected) && b < len(projected) && c < len(projected) {
				samples += rasterTriangle(output, depth, projected[a], projected[b], projected[c], mesh.Color)
			}
		}
	}
	return output
}

func rasterTriangle(output *image.NRGBA, depth []float64, a, b, c viewPoint, tint string) int {
	edge := func(a, b viewPoint, x, y float64) float64 {
		return (x-a.x)*(b.y-a.y) - (y-a.y)*(b.x-a.x)
	}
	area := edge(a, b, c.x, c.y)
	if math.Abs(area) < 0.00001 {
		return 0
	}
	w, h := output.Bounds().Dx(), output.Bounds().Dy()
	left, top := max(0, int(math.Floor(min(a.x, b.x, c.x)))), max(0, int(math.Floor(min(a.y, b.y, c.y))))
	right, bottom := min(w-1, int(math.Ceil(max(a.x, b.x, c.x)))), min(h-1, int(math.Ceil(max(a.y, b.y, c.y))))
	nx := (b.y-a.y)*(c.z-a.z) - (b.z-a.z)*(c.y-a.y)
	ny := (b.z-a.z)*(c.x-a.x) - (b.x-a.x)*(c.z-a.z)
	nz := -area
	if nz < 0 {
		nx, ny, nz = -nx, -ny, -nz
	}
	shade := 0.55 + 0.45*max(0, (-0.28*nx-0.45*ny+0.84*nz)/math.Sqrt(nx*nx+ny*ny+nz*nz))
	rgb, err := strconv.ParseUint(strings.TrimPrefix(tint, "#"), 16, 24)
	if err != nil {
		rgb = 0x4ea496
	}
	fill := color.NRGBA{uint8(float64(byte(rgb>>16)) * shade), uint8(float64(byte(rgb>>8)) * shade), uint8(float64(byte(rgb)) * shade), 255}
	for y := top; y <= bottom; y++ {
		for x := left; x <= right; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			u, v, t := edge(b, c, px, py)/area, edge(c, a, px, py)/area, edge(a, b, px, py)/area
			if u < 0 || v < 0 || t < 0 {
				continue
			}
			z, index := u*a.z+v*b.z+t*c.z, y*w+x
			if z > depth[index] {
				depth[index] = z
				output.SetNRGBA(x, y, fill)
			}
		}
	}
	return (bottom - top + 1) * (right - left + 1)
}
