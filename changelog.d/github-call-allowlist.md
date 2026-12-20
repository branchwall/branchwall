### Security
- GitHub: the server calls only a fixed list of GitHub API endpoints and refuses any other request before it is sent, so it can never read file contents, trees, blobs, archives or diffs. The list, with the reason for each call, is in `pkg/github/README.md`.

### Changed
- GitHub: ahead/behind counts now come from a GraphQL query that returns only counts and commit ids, instead of the REST compare endpoint, whose answer also carried the diff of every changed file. A branch head's date is read from the commit list instead of the single-commit endpoint, which also returned patches. The GitHub App needs no new permissions.
