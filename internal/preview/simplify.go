package preview

import (
	"errors"
	"math"
)

// Keep repeated dense parts small enough to send as interactive preview geometry.
const simplifiedMeshTriangles = 6500

type meshSource struct {
	path string
	id   int
}

func simplifyMesh(object modelObject) (Mesh, error) {
	low := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
	high := [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for _, vertex := range object.Vertices {
		for axis, coordinate := range [...]float64{vertex.X, vertex.Y, vertex.Z} {
			if !finite(coordinate) {
				return Mesh{}, errors.New("invalid 3MF vertex")
			}
			low[axis] = min(low[axis], coordinate)
			high[axis] = max(high[axis], coordinate)
		}
	}
	span := max(high[0]-low[0], high[1]-low[1], high[2]-low[2])
	if !finite(span) || span <= 0 {
		return Mesh{}, errors.New("no surface to simplify")
	}
	for _, resolution := range [...]int{48, 34, 24, 17, 12, 8} {
		mesh, err := clusterMesh(object, low, float64(resolution)/span)
		if err != nil {
			return Mesh{}, err
		}
		if len(mesh.Indices) == 0 {
			break
		}
		if len(mesh.Indices)/3 <= simplifiedMeshTriangles {
			return mesh, nil
		}
	}
	return Mesh{}, errors.New("could not simplify the mesh within preview limits")
}

func clusterMesh(object modelObject, origin [3]float64, scale float64) (Mesh, error) {
	type centroid struct {
		sum   modelVertex
		count int
	}
	cells := make(map[[3]int]uint32)
	centroids := make([]centroid, 0)
	mapping := make([]uint32, len(object.Vertices))
	for i, v := range object.Vertices {
		cell := [3]int{int((v.X - origin[0]) * scale), int((v.Y - origin[1]) * scale), int((v.Z - origin[2]) * scale)}
		index, ok := cells[cell]
		if !ok {
			index = uint32(len(centroids))
			cells[cell] = index
			centroids = append(centroids, centroid{})
		}
		c := &centroids[index]
		c.sum.X += v.X
		c.sum.Y += v.Y
		c.sum.Z += v.Z
		c.count++
		mapping[i] = index
	}
	mesh := Mesh{}
	faces := make(map[[3]uint32]bool)
	for _, face := range object.Triangles {
		if uint64(face.A) >= uint64(len(mapping)) || uint64(face.B) >= uint64(len(mapping)) || uint64(face.C) >= uint64(len(mapping)) {
			return Mesh{}, errors.New("invalid 3MF triangle index")
		}
		a, b, c := mapping[face.A], mapping[face.B], mapping[face.C]
		if a == b || b == c || a == c {
			continue
		}
		lo, hi := min(a, b, c), max(a, b, c)
		key := [3]uint32{lo, a + b + c - lo - hi, hi}
		if !faces[key] {
			faces[key] = true
			mesh.Indices = append(mesh.Indices, a, b, c)
		}
	}
	mesh.Vertices = make([]float32, 0, 3*len(centroids))
	for _, c := range centroids {
		count := float64(c.count)
		mesh.Vertices = append(mesh.Vertices, float32(c.sum.X/count), float32(c.sum.Y/count), float32(c.sum.Z/count))
	}
	return mesh, nil
}
