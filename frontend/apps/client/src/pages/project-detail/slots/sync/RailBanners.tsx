// SLOT of part 8 of https://github.com/nebari-dev/nebi/issues/740 (sync).
// The banners of the versions rail, between the "Versions" heading and
// "Search versions": "New versions on the server" with Choose
// (screens/c52-versions-split-banner, x21-project-churn-model,
// c51-sync-pricing-model-diverged-many--page), "Tags differ from the
// server" with Choose (c56-tags-differ--page, c57-tags-differ-many--page),
// and the gone and denied states of the link. Choose opens the sync
// dialogs (c53, x40, x41, c56--dialog, c57--dialog).
//
// Every one of them appears only in a state part 8 handles, so until it
// fills this file it renders nothing.
export function RailBanners(_props: { projectId: string }) {
  return null;
}
