// SLOT: "Manage access" in the row menu of the server project list, owned
// by part 7 of https://github.com/nebari-dev/nebi/issues/742 (the share
// dialog in the client). The Server page renders it inside the row's menu
// for a project the user can push to (Owner or Can edit), as the prototype
// does; it takes the server project's ID only. Until that part fills it,
// it is the prototype's item, disabled.
//
// For the part that fills it: the row menu is mounted with keepMounted,
// so a dialog this component renders keeps its state when the menu closes
// after the item is chosen.
import { DropdownMenuItem } from '@nebi/ui/components/ui/dropdown-menu';

export function ManageAccessMenuItem({
  serverProjectId: _,
}: {
  serverProjectId: string;
}) {
  return <DropdownMenuItem disabled>Manage access</DropdownMenuItem>;
}
