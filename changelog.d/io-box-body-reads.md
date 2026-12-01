### Fixed

- `DecodeBox` and `DecodeFile` stop at the end of a top-level `dac3` or `dec3` box, and reject `vtte`, `vttn` and
  `ttmn` boxes that have a payload, as the SliceReader decoders do
