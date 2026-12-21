### Fixed

- `DecodeESDescriptor`, `DecodeDecoderConfigDescriptor`, and `DecodeSLConfigDescriptor` reject descriptor sizes outside
  their declared bounds and propagate slice reader errors on unknown-data fallbacks
