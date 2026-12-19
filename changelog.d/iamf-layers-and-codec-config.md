### Fixed

- `iamf` scalable channel layout parsing no longer prepends `nil` entries to `IamfAudioElement.Layers` or doubles
  `NumLayers`
- `iamf.FlacDecoderConfig` reads the 20-bit sample rate from STREAMINFO byte offset 10 instead of offset 0
- `iamf.PcmDecoderConfig` rejects bit depths other than 16, 24, and 32
