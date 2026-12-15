// "Publish" in a version's toolbar, and the dialog it opens: the publish
// slot of the project page (src/pages/project-detail/slots/publish/).
// Nothing for a version that is on the server only: it has to be pulled
// before it can be published, as in the prototype.
import { Button } from '@nebi/ui/components/ui/button';
import { Dialog, DialogTrigger } from '@nebi/ui/components/ui/dialog';
import { Upload } from 'lucide-react';
import { useState } from 'react';
import { PublishDialogContent } from './PublishDialog';
import { useVersionSummary } from './useVersionSummary';

interface PublishButtonProps {
  projectId: string;
  versionId: string;
}

export function PublishButton({ projectId, versionId }: PublishButtonProps) {
  const [open, setOpen] = useState(false);
  const { version } = useVersionSummary(projectId, versionId);
  if (!version || version.sync_state === 'server_only') return null;
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger
        render={<Button variant="secondary" size="sm" data-tour="publish" />}
      >
        <Upload aria-hidden="true" />
        Publish
      </DialogTrigger>
      <PublishDialogContent
        projectId={projectId}
        versionId={version.id ?? versionId}
        onDone={() => setOpen(false)}
      />
    </Dialog>
  );
}
