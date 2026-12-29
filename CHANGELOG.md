# Changelog

## [0.0.1] - 2026-12-29

### Added

- Hosts and guests can copy a meeting invitation from the room page or the people panel. The invitation includes the meeting title and a clean room link.
- Operators can install Stoa from a versioned container image or a Linux archive for amd64 or arm64. Each release includes SHA-256 checksums for the archives.

### Changed

- Stoa adjusts camera quality to each viewer's connection and prioritizes pinned cameras and active speakers. Screen sharing keeps priority when bandwidth falls.
- On Linux, Stoa requests larger UDP buffers and logs a warning if the kernel limits them. Existing installations can keep their room data, session key, recordings and server flags.

### Fixed

- Video forwarding continues when RTP sequence numbers wrap around.
- A larger send queue reduces audio drops when many participants send feedback at the same time.

[0.0.1]: https://github.com/nbtca/stoa/releases/tag/v0.0.1
