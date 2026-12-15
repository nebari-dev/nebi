// SLOT of part 6 of https://github.com/nebari-dev/nebi/issues/740
// (registries and publishing). "Published to ghcr.io/example-org/project_1:stable"
// at the end of the version details' meta line, after the sync marker,
// with a package icon. The meta line is a flex row with gap-2: render the
// "·" separator yourself, before the text (as an aria-hidden span with
// text-muted-foreground), and null when there is nothing. Prototype:
// screens/c12-project-details-other-version-selected, c19-publish--saved.
//
// It appears only once a version is published, a state part 6 creates, so
// until it fills this file it renders nothing.
export function PublishedTo(_props: { projectId: string; versionId: string }) {
  return null;
}
