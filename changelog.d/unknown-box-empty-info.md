### Fixed

- `UnknownBox.Info` writes a data line only for a box with payload, so `MoreInfoLevel` and the `mp4ff-info`
  levels hint skip boxes without payload, such as the QuickTime terminator atom
