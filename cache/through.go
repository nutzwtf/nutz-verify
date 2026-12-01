package cache

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"

	"github.com/nutzwtf/nutz-verify/chain"
)

// MarkFileName is the Cache's one sidecar: the block the last whole Sync read through, and
// its hash (ADR-0008).
//
// The log says nothing about blocks that carried no transfer, so without it a Sync resumes
// after the newest record and reads every quiet block since again, on every run. The mark
// is what lets it start after the quiet stretch instead. It is a hint, never history: it is
// used only when the chain still has its block, it is written only after the records it
// covers are on disk, and anything that takes records away (a truncation, a repair, Fresh)
// deletes it. A missing or damaged mark costs a re-read and nothing else.
const MarkFileName = "through"

const (
	markMagic = "NUTZTHRU"
	markSize  = 8 + 8 + 32 + 4 // magic, block number, block hash, CRC32C over all three
)

type mark struct {
	number uint64
	hash   chain.Hash
}

// readMark is the mark on disk, and false when there is none or it fails its checksum.
func (c *Cache) readMark() (mark, bool) {
	buf, err := os.ReadFile(filepath.Join(c.dir, MarkFileName))
	if err != nil || len(buf) != markSize || string(buf[0:8]) != markMagic ||
		binary.BigEndian.Uint32(buf[48:52]) != crc32.Checksum(buf[:48], crcTable) {
		return mark{}, false
	}

	m := mark{number: binary.BigEndian.Uint64(buf[8:16])}
	copy(m.hash[:], buf[16:48])

	return m, true
}

// writeMark replaces the mark with block. The caller has made every record through block
// durable first; the rename makes the new mark appear whole or not at all.
func (c *Cache) writeMark(block chain.Block) error {
	var buf [markSize]byte
	copy(buf[0:8], markMagic)
	binary.BigEndian.PutUint64(buf[8:16], block.Number)
	copy(buf[16:48], block.Hash[:])
	binary.BigEndian.PutUint32(buf[48:52], crc32.Checksum(buf[:48], crcTable))

	path := filepath.Join(c.dir, MarkFileName)
	tmp := path + ".tmp"
	if err := writeSynced(tmp, buf[:]); err != nil {
		return fmt.Errorf("cache: writing the mark: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("cache: writing the mark: %w", err)
	}

	return nil
}

func writeSynced(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()

		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()

		return err
	}

	return f.Close()
}

// dropMark deletes the mark, so the next Sync resumes after the newest record.
func (c *Cache) dropMark() error {
	if err := os.Remove(filepath.Join(c.dir, MarkFileName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("cache: dropping the mark: %w", err)
	}

	return nil
}
