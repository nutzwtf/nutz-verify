package epoch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nutzwtf/nutz-verify/chain"
)

// DistributorFileName is the Distributor's two streams, ExcludedAppended and RootPosted, as
// the last run read them, beside the Cache's transfer log (ADR-0009).
//
// Both are read from the Distributor's deploy block, and on a provider that caps eth_getLogs
// at a few thousand blocks that is thousands of pages for a handful of logs, on every run.
// The file holds the logs and the block they were read through, with its hash; the next run
// reads only the blocks after it, when the chain still has that block. One canonical block
// vouches for every block before it, so every held log is still on the chain. A missing,
// damaged or foreign file, a tip behind it, or --fresh is a read from the deploy block.
const DistributorFileName = "distributor.json"

const distributorFormat = 1

// heldStreams is the file's body. The checksum covers its canonical JSON.
type heldStreams struct {
	Format      int                `json:"format"`
	ChainID     uint64             `json:"chainId"`
	Distributor chain.Address      `json:"distributor"`
	From        uint64             `json:"from"`
	Through     uint64             `json:"through"`
	ThroughHash chain.Hash         `json:"throughHash"`
	Exclusions  []chain.Exclusion  `json:"exclusions"`
	Roots       []chain.RootPosted `json:"roots"`
}

type heldFile struct {
	SHA256 string          `json:"sha256"`
	Body   json.RawMessage `json:"body"`
}

// distributorLogs is the whole ExcludedAppended and RootPosted streams through the tip, read
// once per Engine: from the held file where it still stands, and from the chain after it.
func (e *Engine) distributorLogs(ctx context.Context) error {
	if e.distLoaded {
		return nil
	}

	tip := e.tip.Block
	from := e.dep.DistributorBlock
	held := heldStreams{}

	if h, ok := e.readHeld(); ok && !e.opts.Fresh && h.Through >= from && h.Through <= tip.Number {
		block, err := e.reader.BlockByNumber(ctx, h.Through)
		if err != nil {
			return fmt.Errorf("epoch: checking the held Distributor logs at block %d: %w", h.Through, err)
		}
		if block.Hash == h.ThroughHash {
			held = h
			from = h.Through + 1
		}
	}

	if from <= tip.Number {
		e.progress("distributor: reading blocks %d..%d", from, tip.Number)

		exclusions, err := e.reader.Exclusions(ctx, from, tip.Number)
		if err != nil {
			return err
		}
		roots, err := e.reader.Roots(ctx, from, tip.Number)
		if err != nil {
			return err
		}

		held.Exclusions = append(held.Exclusions, exclusions...)
		held.Roots = append(held.Roots, roots...)
	}

	held.Format = distributorFormat
	held.ChainID = e.dep.ChainID
	held.Distributor = e.dep.Distributor
	held.From = e.dep.DistributorBlock
	held.Through = tip.Number
	held.ThroughHash = tip.Hash
	if err := e.writeHeld(held); err != nil {
		return err
	}

	e.distExclusions = held.Exclusions
	e.distRoots = held.Roots
	e.distLoaded = true

	return nil
}

// readHeld is the file, and false when there is none, it fails its checksum, or it is for
// another chain, Distributor or deploy block.
func (e *Engine) readHeld() (heldStreams, bool) {
	raw, err := os.ReadFile(filepath.Join(e.cacheDir, DistributorFileName))
	if err != nil {
		return heldStreams{}, false
	}

	var file heldFile
	if json.Unmarshal(raw, &file) != nil {
		return heldStreams{}, false
	}
	sum := sha256.Sum256(file.Body)
	if hex.EncodeToString(sum[:]) != file.SHA256 {
		return heldStreams{}, false
	}

	var h heldStreams
	dec := json.NewDecoder(bytes.NewReader(file.Body))
	dec.DisallowUnknownFields()
	if dec.Decode(&h) != nil {
		return heldStreams{}, false
	}
	if h.Format != distributorFormat || h.ChainID != e.dep.ChainID || h.Distributor != e.dep.Distributor ||
		h.From != e.dep.DistributorBlock {
		return heldStreams{}, false
	}

	return h, true
}

// writeHeld replaces the file whole: a temporary file, fsynced, then renamed over it.
func (e *Engine) writeHeld(h heldStreams) error {
	body, err := json.Marshal(h)
	if err != nil {
		return fmt.Errorf("epoch: encoding the Distributor logs: %w", err)
	}
	sum := sha256.Sum256(body)
	raw, err := json.Marshal(heldFile{SHA256: hex.EncodeToString(sum[:]), Body: body})
	if err != nil {
		return fmt.Errorf("epoch: encoding the Distributor logs: %w", err)
	}

	// A temporary file of its own, so two runs over one Cache directory never write into
	// each other's; whichever renames last wins, and both wrote a whole, valid file.
	f, err := os.CreateTemp(e.cacheDir, DistributorFileName+".*.tmp")
	if err != nil {
		return fmt.Errorf("epoch: writing the Distributor logs: %w", err)
	}
	tmp := f.Name()
	defer os.Remove(tmp) // a no-op once renamed
	if err := f.Chmod(0o644); err != nil {
		f.Close()

		return fmt.Errorf("epoch: writing the Distributor logs: %w", err)
	}
	if _, err := f.Write(raw); err != nil {
		f.Close()

		return fmt.Errorf("epoch: writing the Distributor logs: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()

		return fmt.Errorf("epoch: writing the Distributor logs: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("epoch: writing the Distributor logs: %w", err)
	}
	if err := os.Rename(tmp, filepath.Join(e.cacheDir, DistributorFileName)); err != nil {
		return fmt.Errorf("epoch: writing the Distributor logs: %w", err)
	}

	return nil
}

// rootsIn is the held RootPosted stream within the inclusive block range, in block order.
func (e *Engine) rootsIn(from, to uint64) []chain.RootPosted {
	var out []chain.RootPosted
	for _, r := range e.distRoots {
		if r.BlockNumber >= from && r.BlockNumber <= to {
			out = append(out, r)
		}
	}

	return out
}
