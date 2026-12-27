//go:build !darwin

package desktopvideo

import "image"

type Decoder struct{}

func CanDecode(codec string) bool                   { return false }
func NewDecoder() *Decoder                          { return &Decoder{} }
func (*Decoder) Decode([]byte) (image.Image, error) { return nil, ErrUnsupported }
func (*Decoder) Close()                             {}
