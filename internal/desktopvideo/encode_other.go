//go:build !darwin || ios

package desktopvideo

type Encoder struct{}

func NewEncoder(string, int, int, int, int) (*Encoder, error) { return nil, ErrUnsupported }
func (*Encoder) SetBitrate(int) error                         { return ErrUnsupported }
func (*Encoder) Encode(uintptr, bool) ([]byte, error)         { return nil, ErrUnsupported }
func (*Encoder) Close()                                       {}
