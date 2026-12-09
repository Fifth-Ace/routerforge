//go:build linux

package universalbackup

import (
	"bufio"
	"bytes"
	"errors"
	"io"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
)

const rffMagic = "RFRFF\n"
const rffVersion = 2
const rffWindow = 1 << 20

var (
	ErrRFFFormat    = errors.New("BACKUP_INVALID_RFF_HEADER")
	ErrRFFVersion   = errors.New("BACKUP_UNSUPPORTED_RFF_VERSION")
	ErrRFFIntegrity = errors.New("BACKUP_RFF_INTEGRITY_FAILED")
)

type RFFFormat struct {
	Version     int    `json:"version"`
	Compression string `json:"compression"`
	Level       int    `json:"level"`
	Profile     string `json:"profile,omitempty"`
	Encrypted   bool   `json:"encrypted"`
}

type RFFOptions struct {
	Profile   string
	Encrypted bool
}

func rffProfile(level byte) string {
	switch level {
	case 2:
		return "fast"
	case 6:
		return "balanced"
	case 17:
		return "maximum"
	default:
		return ""
	}
}

func (opt RFFOptions) header() (RFFFormat, []byte, error) {
	var level byte
	switch opt.Profile {
	case "fast":
		level = 2
	case "", "balanced":
		level = 6
	case "maximum":
		level = 17
	default:
		return RFFFormat{}, nil, ErrRFFFormat
	}
	header := append([]byte(rffMagic), rffVersion, 1, level, 0)
	if opt.Encrypted {
		header[len(header)-1] = 1
	}
	return RFFFormat{rffVersion, "zstd", int(level), rffProfile(level), opt.Encrypted}, header, nil
}

func readRFFHeader(r *bufio.Reader) (RFFFormat, []byte, error) {
	prefix, e := r.Peek(len(rffMagic))
	if e != nil {
		return RFFFormat{}, nil, ErrRFFFormat
	}
	if string(prefix) != rffMagic {
		legacy, e := r.Peek(len(envelopeMagic))
		if e != nil || string(legacy) != envelopeMagic {
			return RFFFormat{}, nil, ErrRFFFormat
		}
		return RFFFormat{Version: 1, Compression: "gzip", Level: 1, Encrypted: true}, nil, nil
	}
	header := make([]byte, len(rffMagic)+4)
	if _, e = io.ReadFull(r, header); e != nil {
		return RFFFormat{}, nil, ErrRFFFormat
	}
	version, compression, level, protection := header[len(rffMagic)], header[len(rffMagic)+1], header[len(rffMagic)+2], header[len(rffMagic)+3]
	if version != rffVersion {
		return RFFFormat{}, nil, ErrRFFVersion
	}
	profile := rffProfile(level)
	if compression != 1 || profile == "" || protection > 1 {
		return RFFFormat{}, nil, ErrRFFFormat
	}
	return RFFFormat{int(version), "zstd", int(level), profile, protection == 1}, header, nil
}

// DetectBackupUpload identifies an archive by its bytes and replays those
// bytes to the selected verifier. Shared legacy magic requires a bounded,
// authenticated probe of the first gzip payload header.
func DetectBackupUpload(input io.Reader, key string) (string, io.Reader, error) {
	br := bufio.NewReader(input)
	magic, err := br.Peek(len(rffMagic))
	if err != nil {
		return "", nil, ErrRFFFormat
	}
	if string(magic) == rffMagic {
		return "rff", br, nil
	}
	if magic[0] == 0x1f && magic[1] == 0x8b {
		return "tar.gz", br, nil
	}
	if magic, err = br.Peek(len(envelopeMagic)); err != nil || string(magic) != envelopeMagic {
		return "", nil, ErrRFFFormat
	}
	var prefix bytes.Buffer
	probe := io.TeeReader(io.LimitReader(br, 2*(envelopeChunk+64)), &prefix)
	dec, err := newEnvelopeReader(probe, key)
	if err != nil {
		return "", nil, err
	}
	full, err := fb.HasLegacyMarker(dec)
	if err != nil {
		if errors.Is(dec.err, ErrEncryption) {
			return "", nil, ErrEncryption
		}
		return "", nil, err
	}
	format := "rfub"
	if full {
		format = "rff"
	}
	return format, io.MultiReader(&prefix, br), nil
}
