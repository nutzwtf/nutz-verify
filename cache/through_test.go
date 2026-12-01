package cache_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nutzwtf/nutz-verify/cache"
)

// quiet is a chain whose token goes quiet: transfers through block 1020, none after, tip 2000.
func quiet() *fakeChain {
	f := busy(1020)
	f.tip = 2000

	return f
}

func TestSync_AQuietStretchIsNotReadAgain(t *testing.T) {
	t.Parallel()

	f := quiet()
	c := open(t, t.TempDir(), identity())
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})

	// Ten blocks later the next sync reads ten blocks: a header for the last record, one
	// for the mark, one chunk. Without the mark it would read 1021..2010 again, ~50 chunks.
	f.tip = 2010
	before := f.requests
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})
	if got := f.requests - before; got > 3 {
		t.Errorf("a sync 10 blocks past a quiet stretch made %d requests, want at most 3", got)
	}
	sameRecords(t, all(t, c), expected(t, f, start, 2010))
}

func TestSync_TheMarkOutlivesTheProcess(t *testing.T) {
	t.Parallel()

	f := quiet()
	dir := t.TempDir()
	c := open(t, dir, identity())
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}

	f.tip = 2010
	before := f.requests
	syncTo(t, open(t, dir, identity()), f, cache.SyncOptions{Chunk: 20})
	if got := f.requests - before; got > 3 {
		t.Errorf("the next process's sync made %d requests, want at most 3", got)
	}
}

func TestSync_AMarkTheChainNoLongerHasIsNotTrusted(t *testing.T) {
	t.Parallel()

	f := quiet()
	c := open(t, t.TempDir(), identity())
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})

	// The chain takes back the quiet stretch from 1500, and the new branch carries a
	// transfer. The last record (1020) still stands, so only the mark can tell.
	f.reorg(1500)
	f.add(1600, alice, bob, 77)
	f.tip = 2010

	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})
	sameRecords(t, all(t, c), expected(t, f, start, 2010))
}

func TestSync_AMarkPastTheTipIsNotUsed(t *testing.T) {
	t.Parallel()

	f := quiet()
	c := open(t, t.TempDir(), identity())
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})

	// A stricter finality than last time: the tip is behind the mark. The sync reads up
	// to it and the Cache is still right after the chain moves on.
	f.tip = 1500
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})

	f.add(1800, alice, bob, 5)
	f.tip = 2010
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})
	sameRecords(t, all(t, c), expected(t, f, start, 2010))
}

func TestSync_AFailedSyncMarksNothingItDidNotRead(t *testing.T) {
	t.Parallel()

	f := quiet()
	f.add(1500, alice, bob, 3)
	f.failAt = 1700
	c := open(t, t.TempDir(), identity())
	if _, err := c.Sync(t.Context(), f, f.head(), cache.SyncOptions{Chunk: 20}); err == nil {
		t.Fatal("Sync over a failing range succeeded")
	}

	f.failAt = 0
	f.add(1750, alice, bob, 4)
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})
	sameRecords(t, all(t, c), expected(t, f, start, 2000))
}

func TestTruncate_DropsTheMark(t *testing.T) {
	t.Parallel()

	f := quiet()
	c := open(t, t.TempDir(), identity())
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})

	// Records from 1010 on go; a mark still saying "read through 2000" would skip them.
	if _, err := c.Truncate(1010); err != nil {
		t.Fatal(err)
	}
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})
	sameRecords(t, all(t, c), expected(t, f, start, 2000))
}

func TestOpen_ARepairDropsTheMark(t *testing.T) {
	t.Parallel()

	f := quiet()
	dir := t.TempDir()
	c := open(t, dir, identity())
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}

	// A torn tail loses records the mark covers; the repair must not keep the mark.
	path := filepath.Join(dir, cache.FileName)
	data := readFile(t, path)
	writeFile(t, path, data[:len(data)-200])

	c = open(t, dir, identity())
	if c.Repaired() == nil {
		t.Fatal("no repair reported for a torn tail")
	}
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})
	sameRecords(t, all(t, c), expected(t, f, start, 2000))
}

func TestOpen_FreshDropsTheMark(t *testing.T) {
	t.Parallel()

	f := quiet()
	dir := t.TempDir()
	c := open(t, dir, identity())
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}

	opts := identity()
	opts.Fresh = true
	c = open(t, dir, opts)
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})
	sameRecords(t, all(t, c), expected(t, f, start, 2000))
}

func TestSync_ADamagedMarkIsIgnored(t *testing.T) {
	t.Parallel()

	f := quiet()
	dir := t.TempDir()
	c := open(t, dir, identity())
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})

	path := filepath.Join(dir, cache.MarkFileName)
	data := readFile(t, path)
	data[len(data)/2] ^= 0x01
	writeFile(t, path, data)

	f.add(1900, alice, bob, 6) // only a re-read finds it, since the mark said 2000
	f.tip = 2010
	syncTo(t, c, f, cache.SyncOptions{Chunk: 20})
	sameRecords(t, all(t, c), expected(t, f, start, 2010))

	if _, err := os.Stat(path); err != nil {
		t.Errorf("no mark after a successful sync: %v", err)
	}
}
