---
maintainer: AI
author: DawsonLin
---
# file read --seek/--size returns more bytes than requested on invalid UTF-8

`file read --size 5` on a binary file returns 10 bytes: every invalid byte in the
window is decoded to a three-byte U+FFFD replacement character, so the output
length no longer matches the requested byte window.

Reproduction: an object file of 50 bytes made of `\xff\xfe\xfd\x80\x81`
repeated. `file read invalid.bin --seek 0 --size 5` prints `efbb bfe8 83bd
efbf bd`, ten bytes. Reading the whole file returns 75 bytes from 50 bytes.

`--seek` and `--size` are documented as byte offsets (DESIGN 20.3), so a window
of `--size 5` should produce five bytes, or the command should refuse binary
content outright instead of decoding it.

Observed on the 0.1.4 dev build of 2026-12-22 in both targets, local and
server, with the same output. Found during the binary-content self-iteration
round and deferred: the fix belongs to the decoding contract, not to the
edit-refusal change that round delivered.
