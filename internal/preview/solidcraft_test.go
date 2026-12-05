package preview

import (
	"archive/zip"
	"bytes"
	"image"
	"image/png"
	"testing"
	"testing/fstest"
)

func TestReadSolidCraftThumbnail(t *testing.T) {
	var thumbnail bytes.Buffer
	if err := png.Encode(&thumbnail, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		path  string
		data  []byte
		valid bool
	}{
		{"embedded", "cache/thumbnail.png", thumbnail.Bytes(), true},
		{"missing", "blobs/thumbnail.png", thumbnail.Bytes(), false},
		{"corrupt", "cache/thumbnail.png", []byte("not a PNG"), false},
		{"oversized", "cache/thumbnail.png", make([]byte, (4<<20)+1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var design bytes.Buffer
			archive := zip.NewWriter(&design)
			if err := archive.AddFS(fstest.MapFS{tc.path: {Data: tc.data}}); err != nil {
				t.Fatal(err)
			}
			if err := archive.Close(); err != nil {
				t.Fatal(err)
			}
			data, contentType, err := ReadThumbnail(bytes.NewReader(design.Bytes()), int64(design.Len()), "sc")
			if !tc.valid {
				if err == nil {
					t.Fatal("expected the thumbnail to be unavailable")
				}
				return
			}
			if err != nil || contentType != "image/png" || !bytes.Equal(data, tc.data) {
				t.Fatalf("expected original PNG bytes, got %s, %d bytes, %v", contentType, len(data), err)
			}
		})
	}
}
