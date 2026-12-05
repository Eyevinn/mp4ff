### Fixed

- `Dac3Box` and `Dec3Box` methods (`SamplingFrequency`, `BitrateBps`, `Info`, `ChannelInfo`, `GetChannelListFromACMod`) return zero/unknown values instead of panicking on reserved codes or empty substream lists
