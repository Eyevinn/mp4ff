### Fixed

- `FragmentDecoder.DecodeSR` returns an error when a reused box's decoded fields do not match its header's payload
  length, matching `DecodeFileSR`
