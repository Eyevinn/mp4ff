### Fixed

- `Fragment.AddSampleToTrack` and `Fragment.AddFullSampleToTrack` return an error for an unknown
  track ID and leave the fragment unchanged
- `MediaSegment.Fragmentify` keeps the track ID selected by `trex` even when another track comes first
