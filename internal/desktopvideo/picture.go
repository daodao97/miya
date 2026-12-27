package desktopvideo

import (
	"bytes"
	"crypto/sha256"
	"image"
	"image/jpeg"
)

// PictureDecoder belongs to a single display stream. A sharp JPEG may be
// followed by a predicted video frame, so keep its video references alive.
// A nil image without error means a legacy host repeated the previous JPEG.
type PictureDecoder struct {
	video    Decoder
	jpegHash [32]byte
	haveJPEG bool
}

func (d *PictureDecoder) Close() {
	d.video.Close()
	d.haveJPEG = false
}

func (d *PictureDecoder) Decode(data []byte, allowVideo bool) (image.Image, [32]byte, error) {
	hash := sha256.Sum256(data)
	if IsVideo(data) {
		if !allowVideo {
			return nil, hash, ErrUnsupported
		}
		d.haveJPEG = false
		frame, err := d.video.Decode(data)
		return frame, hash, err
	}
	if d.haveJPEG && hash == d.jpegHash {
		return nil, hash, nil
	}
	frame, err := jpeg.Decode(bytes.NewReader(data))
	if err == nil {
		d.haveJPEG, d.jpegHash = true, hash
	}
	return frame, hash, err
}
