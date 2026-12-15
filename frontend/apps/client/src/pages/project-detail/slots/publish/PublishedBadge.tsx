// SLOT of part 6 of https://github.com/nebari-dev/nebi/issues/740
// (registries and publishing). The "Published" badge of the version
// details header, after the tags, "Edit tags" and the Installed badge.
// Prototype: screens/c12-project-details-other-version-selected (badge
// data-variant secondary with a package icon; the shared PublishedBadge
// of @nebi/ui/components/state-badges draws it).
//
// The badge appears only once a version is published, a state part 6
// creates, so until it fills this file it renders nothing.
export function PublishedBadge(_props: {
  projectId: string;
  versionId: string;
}) {
  return null;
}
