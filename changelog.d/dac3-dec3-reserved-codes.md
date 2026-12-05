### Fixed

- `Dac3Box.SamplingFrequency`, `Dac3Box.BitrateBps`, `Info` of `dac3` and `dec3`, and `GetChannelListFromACMod`
  return 0 or "unknown" instead of panicking on reserved code values
- `TrakBox.SetAC3Descriptor` and `TrakBox.SetEC3Descriptor` return an error instead of panicking on a reserved
  `fscod` or a `dec3` without substreams
