### Added

- `File.SegmentLayout` gives the byte ranges of the init segment and of the media segments of a fragmented file,
  with the decode time, presentation time and duration of each media segment from its reference track

### Fixed

- `File.UpdateSidx` with `nonZeroEPT` writes the earliest presentation time of the samples of the first segment,
  not the presentation time of its first sample
