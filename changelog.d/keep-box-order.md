### Fixed

- `DecodeFile` and `DecodeFileSR` keep the order of all top-level boxes, in the new `MediaSegment.StartBoxes` and
  `File.PreSegmentBoxes`, so `Encode` no longer moves or drops boxes. Only boxes after the `mfra` are moved
- `MfraBox.Encode` sets the `mfro` size to the size of the `mfra`
