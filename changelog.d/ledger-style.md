### Added
- TV: a third built-in style, Ledger, for offices that want the board to look like a tool
  rather than a game: no pixel art, smooth lines with rounded corners, commit dots, people
  as their initials on a disc in their colour, states, CI and pull request markers as flat
  chips, and a calm fade when a branch is deleted. Its lanes run in any direction (left to
  right, right to left, up or down), in landscape and portrait. It draws at the screen's
  own resolution with a bundled font (Inter, SIL Open Font License 1.1), so every TV looks
  the same. Dark by default, with a light theme for bright rooms. Pick it in Settings →
  Display → Scene (with its theme and direction), with `?style=ledger` (`&theme=light`,
  `&direction=up`), or from a TV's quick settings.
  It follows the setting for the operating system after a person's name: its own icons, the
  words `linux`, `win` and `mac` on a flat chip, or nothing.

### Changed
- TV: Ledger is now the default style, dark, with its lanes left to right. A server whose
  display settings were saved at least once (any save on Settings → Display) keeps the style
  it saved, Pipeworks included. A server where Display was never saved was showing Pipeworks
  by default and shows Ledger after the upgrade. To go back, pick Pipes or Railway in
  Settings → Display → Scene and save, or add `?style=pipes` (or `?style=rail`) to one TV's
  address, or choose it in that TV's quick settings. Scene packs apply to Pipeworks and
  Branch Line only, so a board that uses one needs one of those styles.
