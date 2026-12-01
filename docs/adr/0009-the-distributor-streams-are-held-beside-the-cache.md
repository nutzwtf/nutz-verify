---
status: accepted
date: 2026-12-01
---

# The Distributor's two streams are held beside the Cache

Every Engine read the Distributor's `ExcludedAppended` and `RootPosted` streams from its deploy block to the tip: the first when it loads, the second for the standing Roots a Compute checks. `SparseLogRange` asks for a million blocks a page, which the public endpoint and Alchemy accept. Chainstack caps `eth_getLogs` at 10,000 blocks, so the Reader halves each page down to 7,812. On 2026-12-01, 34M blocks after deploy, that came to ~4,350 pages per stream, each sent to every endpoint: about 17,000 requests and 16 minutes per Epoch. The indexer opens a new Engine for every Epoch it computes and the warm Signer for every Root it judges, so steady state alone was 400–800k requests a day, more than the plan's month, and it grows with the chain. ADR-0008 fixed the transfer log's version of this; these streams never went through the Cache.

**Decision.** The Engine reads both streams once per run through `distributor.json` in the Cache directory. It holds both streams, the block they were read through with its hash, and the identity (chain, Distributor, deploy block), under a SHA-256 of the body. A run uses the held logs when the file checks out, is for this Deployment, its block is at or below the tip, and the chain still has that block with that hash (one header read). It then reads only the blocks after it, and writes the file again at the new tip, whole, through a temporary file of its own and a rename.

One canonical block vouches for every block before it, since each header commits to its parent, so every held log is still on the chain. A reorg that reaches the held block, a tip behind it (a stricter finality), `--fresh`, or a missing, damaged or foreign file all mean a read from the deploy block, as before.

The narrow backwards searches for the latest Root (`searchBack`, `standingRoot`) use the held stream once an Engine has it, which every Compute does. A run that only asks for the latest Root still reads a few pages back from the tip and nothing more.

## Alternatives

1. **Remember the narrowed page size across runs.** It saves the refused requests, not the 4,350 pages: the cap is the provider's.
2. **Records in the transfer log's binary format.** The streams are sparse, a few thousand logs a year, and are read whole. A JSON file whose body is checksummed is enough, and the transfer log's format stays the one thing ADR-0004 describes.
3. **Drop the provider with the cap.** The Signer and the keeper each cross-check two endpoints, and a second archive provider is not on hand. The cost would also come back with the next provider that caps ranges.

## Consequences

- A warm Engine reads the Distributor streams from the last run's tip: a header and a page or two. A cold one pays the full read once.
- No Root, Exclusion set or report line changes. The file is a cache of public logs, like the transfer log, and deleting it costs one full read.
- The Cache directory holds `transfers.log`, `through` and `distributor.json`, and a `distributor.json.*.tmp` for a moment during a write.
