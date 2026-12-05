package preview

import (
	"archive/zip"
	"bytes"
	"errors"
	"image/png"
	"io"
)

func readSolidCraftThumbnail(input io.ReaderAt, size int64) ([]byte, error) {
	const maxDesignBytes = 256 << 20
	const maxThumbnailBytes = 4 << 20
	const maxThumbnailDimension = 2048
	if size < 0 || size > maxDesignBytes {
		return nil, errors.New("SolidCraft file exceeds preview size limit")
	}
	archive, err := zip.NewReader(input, size)
	if err != nil {
		return nil, err
	}
	for _, entry := range archive.File {
		if entry.Name != "cache/thumbnail.png" {
			continue
		}
		if entry.UncompressedSize64 > maxThumbnailBytes {
			return nil, errors.New("SolidCraft thumbnail exceeds preview size limit")
		}
		reader, err := entry.Open()
		if err != nil {
			return nil, err
		}
		defer reader.Close()
		data, err := io.ReadAll(io.LimitReader(reader, maxThumbnailBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxThumbnailBytes {
			return nil, errors.New("SolidCraft thumbnail exceeds preview size limit")
		}
		config, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		if config.Width > maxThumbnailDimension || config.Height > maxThumbnailDimension {
			return nil, errors.New("SolidCraft thumbnail exceeds preview dimensions")
		}
		if _, err := png.Decode(bytes.NewReader(data)); err != nil {
			return nil, err
		}
		return data, nil
	}
	return nil, errors.New("SolidCraft file has no embedded thumbnail")
}
