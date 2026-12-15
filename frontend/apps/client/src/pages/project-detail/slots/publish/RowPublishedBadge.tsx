// SLOT of part 6 of https://github.com/nebari-dev/nebi/issues/740
// (registries and publishing). The "Published" badge of a row of the
// versions rail, on the second line, after "You · 2 Dec" and before the
// version's short ID. Prototype: screens/c11-project-details-installed-selected
// (rows b6a9d13 and 91d4a2c), c13-version-row.
//
// It appears only once a version is published, a state part 6 creates, so
// until it fills this file it renders nothing.
export function RowPublishedBadge(_props: {
  projectId: string;
  versionId: string;
}) {
  return null;
}
