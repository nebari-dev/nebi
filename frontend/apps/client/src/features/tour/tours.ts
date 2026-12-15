// The page tours, as the prototype has them (screens/x54-tour--*): one
// tour, on the project page, opened by a prompt on the first visit and
// from Help any time after (part 10 of
// https://github.com/nebari-dev/nebi/issues/740). A step points at the
// element with its data-tour attribute; a step whose element is not on the
// page when the tour starts is left out, and the count says so ("1 of 4").

import { markTourSeen } from '@/lib/preferences';

/** Where a step's card sits against its element. */
export type TourPlacement = 'right' | 'bottom' | 'bottom-end';

export interface TourStep {
  id: string;
  /** data-tour values, tried in order: the first on the page is used. */
  targets: string[];
  title: string;
  body: string;
  placement: TourPlacement;
  /** Room around the element inside the highlight, in px (default 6). */
  pad?: number;
  /** The last step: "Done", and no count. */
  finish?: boolean;
}

export interface Tour {
  id: string;
  /** The pages that have this tour. */
  path: RegExp;
  /** The prompt of the first visit. */
  prompt: { title: string; description: string; note: string };
  steps: TourStep[];
}

const projectTour: Tour = {
  id: 'project',
  // The project page, and the same page with a version selected.
  path: /^\/projects\/(?!new$)[^/]+(\/versions\/(?!new$)[^/]+)?\/?$/,
  prompt: {
    title: 'New to Nebi projects?',
    description:
      'Take a 1-minute tour of this page: versions, installing, sharing and publishing.',
    note: 'Not now? You can start it any time from Help.',
  },
  steps: [
    {
      id: 'versions',
      targets: ['rail'],
      title: 'Every change is a new version',
      body: 'A version is a saved snapshot of this project’s packages. You can install any of them again later.',
      placement: 'right',
      pad: 8,
    },
    {
      id: 'installed',
      targets: ['installed', 'install'],
      title: 'One version is installed at a time',
      body: 'The installed version is the one on your disk. Installing another version replaces it.',
      placement: 'bottom',
    },
    {
      id: 'create',
      targets: ['create-version'],
      title: 'Change packages with a new version',
      body: 'Start from any version, edit its packages, and save it as the next version.',
      placement: 'bottom',
    },
    {
      id: 'push',
      targets: ['push'],
      title: 'Push sends your versions to the server',
      body: 'Versions you create stay on this machine until you push them. Teammates only see pushed versions.',
      placement: 'bottom',
    },
    {
      id: 'share',
      targets: ['share'],
      title: 'Share gives teammates access',
      body: 'Add people or groups to this project on your Nebi server. They can import it and pull its versions.',
      placement: 'bottom-end',
    },
    {
      id: 'publish',
      targets: ['publish'],
      title: 'Publish sends a version to a registry',
      body: 'Use it to make a version available outside Nebi, like GHCR or Quay. To work with teammates, use Share.',
      placement: 'bottom',
    },
    {
      id: 'finish',
      targets: ['help'],
      title: 'Come back anytime',
      body: 'Restart this tour from Help whenever you need it.',
      placement: 'bottom-end',
      finish: true,
    },
  ],
};

/** Every tour of the app. */
export const TOURS: readonly Tour[] = [projectTour];

/** The tour of the page at pathname, if it has one. */
export function tourFor(pathname: string): Tour | undefined {
  return TOURS.find((tour) => tour.path.test(pathname));
}

/** The element a step points at, or null when none is on the page. */
export function anchorOf(step: TourStep): HTMLElement | null {
  for (const target of step.targets) {
    const element = document.querySelector<HTMLElement>(
      `[data-tour="${target}"]`,
    );
    if (element) return element;
  }
  return null;
}

/** Marks every tour seen, so no prompt opens (for tests of other screens). */
export function markAllToursSeen(): void {
  for (const tour of TOURS) markTourSeen(tour.id);
}
