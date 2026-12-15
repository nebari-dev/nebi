// SLOT of part 6 of https://github.com/nebari-dev/nebi/issues/740
// (registries and publishing). "Publish" in the version toolbar, after
// "Compare" and before the delete button: it opens the publish dialog.
// Nothing on a version that is on the server only (a publish needs the
// version here). Prototype: screens/c11-project-details-installed-selected,
// c19-publish--*, x61-publish-unpublish--*, x62-publish-edit-reference.
export { PublishButton as PublishAction } from '@/features/publish/PublishButton';
