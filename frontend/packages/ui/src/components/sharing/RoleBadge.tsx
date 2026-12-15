import { ROLE_LABELS, type Role } from '@nebi/ui/lib/roles';
import { cn } from '@nebi/ui/lib/utils';

/**
 * A role, as the prototype shows it in the "Your role" column and in the
 * share dialog: its label as plain text, Owner, Can edit or Can view.
 */
export function RoleBadge({
  role,
  className,
}: {
  role: Role;
  className?: string;
}) {
  return (
    <span data-slot="role-badge" data-role={role} className={cn(className)}>
      {ROLE_LABELS[role]}
    </span>
  );
}
