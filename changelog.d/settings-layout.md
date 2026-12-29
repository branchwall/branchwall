### Changed
- Settings: the page has a new layout. A sidebar replaces the row of tabs: Repos, People, Display (with its Scene, Workers, Lanes, Markers, Screen and Animations sections one click away) and Packs, then Privacy, Updates and Status. The top bar says where you are, as in `BRANCHWALL / settings / display / lanes`. On a phone the sidebar folds into a menu under the top bar. Existing links to a page or section (`/settings/#display/lanes`) still work.
- Settings: when Branchwall is embedded in another service, that service's links (`SettingsLinks`) are in the sidebar, under **More**. The top bar stays on one row, with the theme switch at its right edge, at every width.

### Fixed
- Settings: "Skip to content" moves to the content of the page you are on, instead of opening Repos.
- Settings: if you choose to stay on Display because of unsaved changes, the address keeps the section you were in.
- Shared style sheet (`/ui/branchwall.css`): on phones the theme switch is at the right edge of the top bar on pages with a row of links there, not beside the page's name.
