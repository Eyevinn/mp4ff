### Added

- `avc.DecodeSEIMessage` and `sei.DecodePicTimingAvcSEIWithParams` with `sei.AVCPicTimingParams` decode AVC pic_timing
  SEI messages with the SPS values they depend on; `PicTimingAvcSEI.NoPicStruct` marks a message without pic_struct

### Fixed

- `avc.ParseSEINalu` and `mp4ff-nallister` decode AVC pic_timing SEI messages without pic_struct when
  pic_struct_present_flag is 0, with two clocks for pic_struct 7, and with 24-bit time offsets without HRD parameters
- `PicTimingAvcSEI.Payload` and `avc.CreateSEINalu` write bit_equal_to_one after an AVC pic_timing message that does not
  end on a byte boundary
