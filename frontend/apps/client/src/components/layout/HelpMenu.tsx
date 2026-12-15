// The top bar's Help menu, as the prototype has it. The page tours are
// part 10 of https://github.com/nebari-dev/nebi/issues/740: until then no
// page has one, so "Take the page tour" reads "No tour for this page yet"
// and is disabled. Part 10 fills TOURS and starts the tour.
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

export const DOCS_URL = 'https://github.com/nebari-dev/nebi';

/** The pages that have a tour, by path pattern. Part 10 adds them. */
const TOURS: RegExp[] = [];

export function HelpMenu() {
  const { pathname } = useLocation();
  const hasTour = TOURS.some((pattern) => pattern.test(pathname));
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
          <DropdownMenuItem disabled={!hasTour}>
            <Route aria-hidden="true" />
            {hasTour ? 'Take the page tour' : 'No tour for this page yet'}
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
