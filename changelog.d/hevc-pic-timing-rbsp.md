### Fixed

- `sei.DecodePicTimingHevcSEI` and `hevc.ParseSEINalu` read the pic_timing payload as RBSP, and keep a byte 3
  that follows two zero bytes instead of dropping it as an emulation prevention byte
