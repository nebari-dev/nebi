// "Files" under Environment specification (screens/x11-project-files):
// View pixi.toml, View pixi.lock, and Download pixi.toml and pixi.lock
// (.zip). The views are a dialog with the file and Copy code
// (x60-project-view-pixi-toml; the prototype does not build View
// pixi.lock, so it is the same dialog). The download is the version's
// archive: in the desktop window the native save dialog
// (POST /desktop/save-file, when GET /capabilities says save_file), in a
// browser a plain link with a download attribute (assumption 42 of
// https://github.com/nebari-dev/nebi/issues/740).
import { ErrorState, LoadingState } from '@nebi/ui/components/state-blocks';
import { CodeBlock, CodeBlockBody } from '@nebi/ui/components/ui/code-block';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@nebi/ui/components/ui/dialog';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuPortal,
  DropdownMenuTrigger,
} from '@nebi/ui/components/ui/dropdown-menu';
import { VersionName } from '@nebi/ui/components/version-name';
import { ChevronDown, CodeXml, Download } from 'lucide-react';
import { type RefObject, useRef, useState } from 'react';
import { versionsApi } from '@/api/versions';
import { useCapabilities } from '@/hooks/useSystem';
import { useVersionFile } from '@/hooks/useVersions';
import { errorText } from '@/lib/errors';
import { useSaveArchive } from './hooks';
import type { PageVersion } from './model';

type FileName = 'pixi.toml' | 'pixi.lock';

interface FilesMenuProps {
  projectId: string;
  version: PageVersion;
  /** The project's folder, shown under the file of the installed version. */
  projectPath: string;
}

export function FilesMenu({ projectId, version, projectPath }: FilesMenuProps) {
  const [viewing, setViewing] = useState<FileName | null>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const capabilities = useCapabilities();
  const saveFile = !!capabilities.data?.save_file;
  const save = useSaveArchive(projectId);
  return (
    <>
      <DropdownMenu modal={false}>
        <DropdownMenuTrigger
          ref={trigger}
          variant="outline"
          className="h-6 gap-1 px-2 text-xs"
        >
          Files
          {/* 12 px, the prototype's: the trigger is a default-size button,
              whose own icon size would be 16 px. */}
          <ChevronDown aria-hidden="true" className="size-3" />
        </DropdownMenuTrigger>
        <DropdownMenuPortal>
          <DropdownMenuContent align="end" className="w-auto">
            <DropdownMenuItem onClick={() => setViewing('pixi.toml')}>
              <CodeXml aria-hidden="true" />
              View pixi.toml
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => setViewing('pixi.lock')}>
              <CodeXml aria-hidden="true" />
              View pixi.lock
            </DropdownMenuItem>
            {saveFile ? (
              <DropdownMenuItem
                disabled={save.isPending}
                onClick={() => save.mutate(version.id)}
              >
                <Download aria-hidden="true" />
                Download pixi.toml and pixi.lock (.zip)
              </DropdownMenuItem>
            ) : (
              <DropdownMenuItem
                render={
                  <a
                    href={versionsApi.archiveUrl(projectId, version.id)}
                    download
                  />
                }
              >
                <Download aria-hidden="true" />
                Download pixi.toml and pixi.lock (.zip)
              </DropdownMenuItem>
            )}
          </DropdownMenuContent>
        </DropdownMenuPortal>
      </DropdownMenu>
      <FileDialog
        projectId={projectId}
        version={version}
        name={viewing}
        path={version.installed ? `${projectPath}/${viewing}` : undefined}
        onClose={() => setViewing(null)}
        finalFocus={trigger}
      />
    </>
  );
}

function FileDialog({
  projectId,
  version,
  name,
  path,
  onClose,
  finalFocus,
}: {
  projectId: string;
  version: PageVersion;
  name: FileName | null;
  path?: string;
  onClose: () => void;
  finalFocus: RefObject<HTMLElement | null>;
}) {
  const file = useVersionFile(
    projectId,
    version.id,
    name ?? 'pixi.toml',
    name !== null,
  );
  return (
    <Dialog
      open={name !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-[670px]" finalFocus={finalFocus}>
        <DialogHeader>
          <DialogTitle>{name}</DialogTitle>
          <DialogDescription render={<div />} className="flex flex-col gap-1">
            <VersionName
              version={version}
              className="text-muted-foreground-strong"
            />
            {path ? <span>{path}</span> : null}
          </DialogDescription>
        </DialogHeader>
        {file.data !== undefined ? (
          <CodeBlock code={file.data} className="w-full">
            <CodeBlockBody maxLines={18} />
          </CodeBlock>
        ) : file.isError ? (
          <ErrorState
            title={`Couldn’t load ${name}`}
            description={errorText(file.error)}
            onRetry={() => void file.refetch()}
            retrying={file.isFetching}
          />
        ) : (
          <LoadingState label={`Loading ${name}`} className="my-8 mt-8" />
        )}
      </DialogContent>
    </Dialog>
  );
}
