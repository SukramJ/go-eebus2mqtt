# Provenance: where facts and files come from

go-eebus2mqtt states facts about things it does not own: SHIP, SPINE and the use
cases, the eeBUS libraries, evcc, control boxes and Home Assistant. A reader has
to be able to check every one of them.

## Where a fact comes from

1. **The EEBus specifications** decide. They are © EEBus Initiative e.V., are not
   included here and can be obtained from <https://www.eebus.org>. A sentence that
   rests on them names document, version and section and is our reading in our own
   words; a quotation is one short sentence, in quotation marks, with its place.
2. **The libraries** (eebus-go, ship-go, spine-go) and **evcc** are cited by
   `path:line`, the libraries at the tag in `go.mod` or the one named, evcc at the
   commit named. evcc shows how another implementation behaves; it is never above
   the specification.
3. What no source shows is marked **unverified**.

[notes/lpc-lpp-facts.md](../notes/lpc-lpp-facts.md),
[notes/fork-diff-facts.md](../notes/fork-diff-facts.md),
[notes/conformance-catalog.md](../notes/conformance-catalog.md) and
[notes/transport-ids.md](../notes/transport-ids.md) hold what was read, with the
source per row.

## Where the files come from

1. The second line of a file's head names the project's authors, those of
   [`AUTHORS`](../AUTHORS). A file with a portion of another project names it on
   the same line, with holder and licence:

   ```text
   // SPDX-License-Identifier: MIT
   // Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from <project>, Copyright <years> <holder>, <licence>.
   ```

   A portion is about five statements, members or table rows in the source's
   order that neither a protocol nor a required behaviour fixes; in doubt it is
   one. A test that names a project as where a value, a case or a behaviour is
   from has its notice too.
2. A file, or a connected part of it, that follows a source file function by
   function says so in a comment of its own:
   `// Structure: parallel to <path> (<project>) — <reason>.`
3. Comments and pages are in this project's own words. Another project is
   described, not judged. A comment or a page says what holds and why, without
   the number of a working paper.

`script/headercheck` holds this with the tests: the heads, the notices in
[THIRD-PARTY-NOTICES.md](../THIRD-PARTY-NOTICES.md), the labels, and the lists
beside it (`works.tsv`, `unheaded.tsv`, `decided.tsv`, `labelled.tsv`). It holds
what a file says, not whether it says enough: a portion without a word of it is
found by comparing with the sources, which is a read.
