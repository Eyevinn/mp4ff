### Fixed

- Decoding a `dOps` box returns an error if the payload size does not match the channel mapping family and
  channel count, also for `DecodeBox` when there are bytes after the last field
