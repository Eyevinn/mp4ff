### Fixed

- `av1.IsRAPSample` and `examples/ivf-to-mp4` no longer report a sample as a random-access point when its key frame
  has `show_frame` 0, as for forward key frames
