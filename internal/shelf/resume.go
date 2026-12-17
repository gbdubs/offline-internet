package shelf

import (
	"encoding/binary"
	"io"
	"os"

	"github.com/klauspost/compress/zstd"
)

// Full text can take tens of thousands of requests. Keep a compressed copy
// of the completed prefix until the ZIM is published. One file avoids a
// directory of thousands of tiny files on removable drives. Each record is
// an ebook number, compressed length and one checksummed zstd frame.
type textCache struct {
	file      *os.File
	pos       int64
	replaying bool
	enc       *zstd.Encoder
	dec       *zstd.Decoder
}

func openCache(path string) (*textCache, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest))
	if err != nil {
		f.Close()
		return nil, err
	}
	dec, err := zstd.NewReader(nil, zstd.WithDecoderMaxMemory(64<<20))
	if err != nil {
		enc.Close()
		f.Close()
		return nil, err
	}
	return &textCache{file: f, enc: enc, dec: dec, replaying: true}, nil
}

func (c *textCache) close() {
	c.file.Close()
	c.enc.Close()
	c.dec.Close()
}

// Stop replay at the first changed book or interrupted write. The next
// append replaces that record and any stale tail.
func (c *textCache) read(id int) ([]byte, error) {
	if !c.replaying {
		return nil, nil
	}
	if data := c.next(id); data != nil {
		return data, nil
	}
	c.replaying = false
	if err := c.file.Truncate(c.pos); err != nil {
		return nil, err
	}
	_, err := c.file.Seek(c.pos, io.SeekStart)
	return nil, err
}

func (c *textCache) next(id int) []byte {
	var header [8]byte
	if _, err := io.ReadFull(c.file, header[:]); err != nil {
		return nil
	}
	n := binary.LittleEndian.Uint32(header[4:])
	if binary.LittleEndian.Uint32(header[:]) != uint32(id) || n > 65<<20 {
		return nil
	}
	raw := make([]byte, n)
	if _, err := io.ReadFull(c.file, raw); err != nil {
		return nil
	}
	data, err := c.dec.DecodeAll(raw, nil)
	if err != nil || len(data) == 0 {
		return nil
	}
	c.pos += int64(8 + n)
	return data
}

func (c *textCache) append(id int, data []byte) error {
	frame := c.enc.EncodeAll(data, make([]byte, 8))
	binary.LittleEndian.PutUint32(frame, uint32(id))
	binary.LittleEndian.PutUint32(frame[4:], uint32(len(frame)-8))
	_, err := c.file.Write(frame)
	return err
}
