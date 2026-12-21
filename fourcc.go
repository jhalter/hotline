package hotline

import "fmt"

// A FourCC is a four-character code: a file's type or creator code, a fork type or a platform.
//
// Encoders write a FourCC as its four bytes, and return an error for one of any other length,
// except that they write the empty FourCC, the zero value, as four zero bytes. Decoders keep the
// four bytes as they are.
type FourCC string

// Fork types, which identify the forks of a flattened file object.
const (
	ForkTypeDATA FourCC = "DATA" // Data fork
	ForkTypeINFO FourCC = "INFO" // Information fork
	ForkTypeMACR FourCC = "MACR" // Mac resource fork
)

// Platforms, which identify the operating system a flattened file object comes from.
const (
	PlatformAMAC FourCC = "AMAC" // Mac OS
	PlatformMWIN FourCC = "MWIN" // Windows
)

// HTXF identifies the file transfer protocol: it starts every transfer connection.
const HTXF = "HTXF"

// appendFourCC appends the encoded code to b, naming it in the error if it is not four bytes.
func appendFourCC(b []byte, name string, code FourCC) ([]byte, error) {
	switch len(code) {
	case 0:
		return append(b, 0, 0, 0, 0), nil
	case 4:
		return append(b, code...), nil
	default:
		return nil, fmt.Errorf("%s %q is %d bytes, not 4", name, string(code), len(code))
	}
}

// fourCC decodes the code at the start of p, which holds at least four bytes.
func fourCC(p []byte) FourCC {
	return FourCC(p[:4])
}
