// The top bar's Help menu, as the prototype has it (screens/x51, x52):
// "Take the page tour" on a page that has a tour (src/features/tour), else
// "No tour for this page yet", disabled; then Docs, in a new tab. No
// notifications bell sits beside it (assumption 40 of
// https://github.com/nebari-dev/nebi/issues/740).
import { headerActionTriggerClassName } from '@nebi/ui/components/theme-menu';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuPortal,
  DropdownMenuTrigger,
} from '@nebi/ui/components/ui/dropdown-menu';
import { cn } from '@nebi/ui/lib/utils';
import { CircleQuestionMark, ExternalLink, Route } from 'lucide-react';
import { useLocation } from 'react-router-dom';
import { useTourState } from '@/features/tour/store';
import { tourFor } from '@/features/tour/tours';

export const DOCS_URL = 'https://github.com/nebari-dev/nebi';

export function HelpMenu() {
  const { pathname } = useLocation();
  const tour = tourFor(pathname);
  const start = useTourState((s) => s.start);
  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger
        variant="ghost"
        data-tour="help"
        className={cn('gap-1.5 px-2', headerActionTriggerClassName)}
      >
        <CircleQuestionMark aria-hidden="true" />
        Help
      </DropdownMenuTrigger>
      <DropdownMenuPortal>
        <DropdownMenuContent align="end" className="w-60">
          <DropdownMenuItem
            disabled={!tour}
            onClick={() => {
              if (tour) start(tour.id);
            }}
          >
            <Route aria-hidden="true" />
            {tour ? 'Take the page tour' : 'No tour for this page yet'}
          </DropdownMenuItem>
          <DropdownMenuItem
            render={<a href={DOCS_URL} target="_blank" rel="noreferrer" />}
          >
            <ExternalLink aria-hidden="true" />
            Docs
            <span className="sr-only">(opens in a new tab)</span>
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenuPortal>
    </DropdownMenu>
  );
}
