### Fixed

- `av1.FrameHeaderDecoder` refreshes all reference frames when `show_existing_frame` shows a key frame, so that
  `GetTileRanges`, `mp4.GetAV1ProtectRanges` and `mp4ff-encrypt` work for streams with forward key frames
