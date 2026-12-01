### Changed

- `SencBox.ParseReadBox` stores subsample patterns in one array, so decoding
  subsample-encrypted fragments makes about 20% fewer allocations
