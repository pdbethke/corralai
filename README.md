# corral/ledger — the record

This branch is corral's own ledger: one signed, hash-linked entry per audit
event — scans, reviews, refutations, adjudications — as gzipped JSON under
`scans/`. It is the paper trail, not a copy of it: the files are the record,
and any DuckDB reads them in place.

Verify the chain from a clean checkout:

    go install github.com/pdbethke/corralai/cmd/corral@v1.0.0-rc.40
    corral verify --ledger . --pub $(cat LEDGER_PUBKEY)

## The chain begins at a checkpoint (2026-11-24)

The first entry is a checkpoint. It names the head it replaced (entry
`e373abb843eb`, 8 entries through 2026-11-16) and the verifier says so. The
founder chose to start the public record over. Those 8 entries are kept in
this branch's git history, and they still verify:

    git clone -b corral/ledger https://github.com/pdbethke/corralai earlier
    git -C earlier checkout 43e221b55ac6bd0fc3dcdc0919f6dbbdc3cd7054
    corral verify --ledger earlier --pub $(cat earlier/LEDGER_PUBKEY)

They began at an earlier checkpoint of their own (2026-11-09), which replaced
168 entries recorded from 2026-09-06 to 2026-11-09. The tag
`ledger-archive/2026-11-09` is this branch as it stood before that one, and it
still verifies:

    git clone --branch ledger-archive/2026-11-09 https://github.com/pdbethke/corralai archive
    corral verify --ledger archive --pub $(cat archive/LEDGER_PUBKEY)

It holds the review rounds against corral itself, their adjudications, and
the scans of flask, Warp, urfave/cli, starlette, pylint and REA.

A wrong entry is retracted by a later entry. Entries are never edited.
