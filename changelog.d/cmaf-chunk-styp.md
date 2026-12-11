### Fixed

- `DecodeFile` and `DecodeFileSR` keep the `styp` of a CMAF chunk or fragment, with `cmfl`, `cmfr` or `cmff` but not
  `cmfs`, with the fragment after it, instead of starting a new media segment there
