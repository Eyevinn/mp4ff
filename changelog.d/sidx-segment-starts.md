### Fixed

- `DecodeFile` and `DecodeFileSR` find segment boundaries from a file-level `sidx` in linear instead of quadratic
  time in the number of references and fragments
