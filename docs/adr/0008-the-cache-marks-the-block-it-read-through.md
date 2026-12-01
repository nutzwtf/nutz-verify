---
status: accepted
date: 2026-12-01
---

# The Cache marks the block a sync read through, beside the log

The Cache's log holds Transfer records and nothing else (spec §9: no sidecar manifest). A sync therefore resumes after the newest record, and every block since it that carried no transfer is read again on every run. The package comment priced that as "bounded by how long the token has been quiet", which assumed a token is never quiet for long.

NUTZ was. From block 119,568,566 to 127,014,527, about three weeks, it had no Transfer at all. The warm Signer syncs every fifteen minutes, and the indexer opens a fresh Engine for every Epoch it computes, so each of them read those 7.4M blocks again every time: about 3,700 `eth_getLogs` pages per endpoint per run. On 2026-12-01 that was ~100,000 requests an hour on a paid plan whose month is 20M, and 15 minutes of reading per Epoch for a backlog of ~650 Epochs. A provider's cap on `eth_getLogs` ranges (10,000 blocks on Chainstack) means a larger chunk cannot buy it back.

**Decision.** A sync that reaches its tip records that block's number and hash in a second file beside the log, `through` (magic, number, hash, CRC32C). The next sync starts after it instead of after the newest record when three things hold: the mark is past the newest record, it is at or below this sync's tip, and the chain still has a block with that hash at that number (one header read). Otherwise it is ignored and the sync reads as before.

The mark is a hint and never history, which is what keeps the log's guarantees intact:

- It is written only after every record through it is fsynced, by rename, so it never claims blocks whose records could be lost.
- Anything that takes records away deletes it: `Truncate` (and so every reorg), a repair on open, and `--fresh`.
- A missing, short or damaged mark fails its checksum and is ignored. Deleting it is always safe and costs one re-read.
- A reorg that takes back only quiet blocks leaves every record standing; the mark's own hash is what catches it.

## Alternatives

1. **A checkpoint record in the log.** A zero-value record at the tip would make the log carry the fact itself. But it changes the format version, so every existing Cache refuses to open, and every replay has to skip records that are not transfers.
2. **A daily zero-value transfer from the keeper.** It caps the re-read at a day without touching the Verifier, but it writes our bookkeeping into the token's public history for ever, and every other Verifier user still pays for any quiet stretch.
3. **A larger chunk.** It shrinks the cost by the provider's range cap at best, 5x here, and the cost still grows with the quiet stretch.

## Consequences

- A sync over a quiet token costs one extra header read and then only the new blocks. The cost no longer grows with how long the token has been quiet.
- The log's format, the records and every Root are unchanged; a Cache from v0.6.0 opens as-is and gets its first mark at its next sync.
- The Cache directory holds two files instead of one, and `through.tmp` exists for a moment during a write.
