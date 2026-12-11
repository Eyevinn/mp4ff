### Fixed

- `DfLaBox` encoding takes each block's length from `BlockData` and sets the last-block flag only on the final
  block, and decoding returns an error for a truncated block or bytes after the last block
