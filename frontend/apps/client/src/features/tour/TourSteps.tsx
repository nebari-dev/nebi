// A running tour, as the prototype draws it (screens/x54-tour--step-*):
// the page dimmed and blocked, the step's element ringed, and a card
// beside it with the title, the text, "1 of 6", Back and Next (Done on the
// last step) and an "End tour" close button. Escape ends the tour, the
// arrow keys go forward and back, Tab stays in the card. When it ends,
// focus goes back where it was, else to Help.
import { Button } from '@nebi/ui/components/ui/button';
import { cn } from '@nebi/ui/lib/utils';
import { X } from 'lucide-react';
import {
  type CSSProperties,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { anchorOf, type TourStep } from './tours';

// The card's width, its gap to the element and its margin to the window.
const CARD_WIDTH = 320;
const GAP = 12;
const MARGIN = 16;

export function TourSteps({
  steps: all,
  onClose,
}: {
  steps: TourStep[];
  onClose: () => void;
}) {
  // The steps whose element is on the page when the tour starts.
  // biome-ignore lint/correctness/useExhaustiveDependencies: read once, at the start.
  const steps = useMemo(() => all.filter((step) => anchorOf(step)), []);
  const counted = steps.filter((step) => !step.finish).length;
  const [index, setIndex] = useState(0);
  const opener = useRef<Element | null>(document.activeElement);

  const close = useCallback(() => {
    onClose();
    const back = opener.current;
    const target =
      back instanceof HTMLElement && back.isConnected
        ? back
        : document.querySelector<HTMLElement>('[data-tour="help"]');
    target?.focus();
  }, [onClose]);

  const step = steps[index];
  useEffect(() => {
    if (!step) onClose();
  }, [step, onClose]);
  if (!step) return null;

  return (
    <StepCard
      key={step.id}
      step={step}
      counter={step.finish ? null : `${index + 1} of ${counted}`}
      canGoBack={index > 0}
      onNext={() => (index < steps.length - 1 ? setIndex(index + 1) : close())}
      onBack={() => setIndex(Math.max(0, index - 1))}
      onClose={close}
    />
  );
}

interface Box {
  top: number;
  left: number;
  width: number;
  height: number;
}

function StepCard({
  step,
  counter,
  canGoBack,
  onNext,
  onBack,
  onClose,
}: {
  step: TourStep;
  counter: string | null;
  canGoBack: boolean;
  onNext: () => void;
  onBack: () => void;
  onClose: () => void;
}) {
  const titleId = useId();
  const bodyId = useId();
  const card = useRef<HTMLDivElement>(null);
  const next = useRef<HTMLButtonElement>(null);
  const [ring, setRing] = useState<Box | null>(null);
  const [place, setPlace] = useState<CSSProperties | null>(null);

  const measure = useCallback(() => {
    const anchor = anchorOf(step);
    const own = card.current;
    if (!anchor || !own) return;
    const rect = anchor.getBoundingClientRect();
    const pad = step.pad ?? 6;
    const box = {
      top: rect.top - pad,
      left: rect.left - pad,
      width: rect.width + pad * 2,
      height: rect.height + pad * 2,
    };
    setRing(box);
    const height = own.offsetHeight;
    const { innerWidth, innerHeight } = window;
    let top: number;
    let left: number;
    if (step.placement === 'right') {
      left = box.left + box.width + GAP;
      top = box.top;
    } else {
      left =
        step.placement === 'bottom-end'
          ? box.left + box.width - CARD_WIDTH
          : box.left;
      top = box.top + box.height + GAP;
      if (top + height > innerHeight - MARGIN) top = box.top - GAP - height;
    }
    setPlace({
      left: Math.min(Math.max(left, MARGIN), innerWidth - CARD_WIDTH - MARGIN),
      top: Math.min(Math.max(top, MARGIN), innerHeight - height - MARGIN),
    });
  }, [step]);

  useLayoutEffect(() => {
    anchorOf(step)?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
    measure();
    let frame = 0;
    const again = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(measure);
    };
    window.addEventListener('resize', again);
    window.addEventListener('scroll', again, true);
    const observer =
      typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(again);
    observer?.observe(document.body);
    if (card.current) observer?.observe(card.current);
    return () => {
      cancelAnimationFrame(frame);
      window.removeEventListener('resize', again);
      window.removeEventListener('scroll', again, true);
      observer?.disconnect();
    };
  }, [measure, step]);

  const placed = place !== null;
  useEffect(() => {
    if (placed) next.current?.focus();
  }, [placed]);

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') onClose();
      else if (event.key === 'ArrowRight') onNext();
      else if (event.key === 'ArrowLeft' && canGoBack) onBack();
      else return;
      event.preventDefault();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose, onNext, onBack, canGoBack]);

  return (
    <>
      <div className="fixed inset-0 z-50" aria-hidden="true" />
      {ring ? (
        <div
          aria-hidden="true"
          className="pointer-events-none fixed z-50 rounded-lg shadow-[0_0_0_9999px_var(--scrim)] ring-2 ring-primary motion-safe:animate-fade-in"
          style={ring}
        />
      ) : null}
      <div
        ref={card}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={bodyId}
        onKeyDown={(event) => {
          if (event.key !== 'Tab' || !card.current) return;
          const buttons = [
            ...card.current.querySelectorAll<HTMLButtonElement>(
              'button:not([disabled])',
            ),
          ];
          const first = buttons[0];
          const last = buttons[buttons.length - 1];
          if (event.shiftKey && document.activeElement === first) {
            event.preventDefault();
            last?.focus();
          } else if (!event.shiftKey && document.activeElement === last) {
            event.preventDefault();
            first?.focus();
          }
        }}
        className={cn(
          'fixed z-50 w-80 rounded-md border border-border bg-popover p-1 text-popover-foreground shadow-md ring-1 ring-foreground/10',
          placed ? 'motion-safe:animate-slide-up-fade' : 'invisible',
        )}
        style={place ?? { top: 0, left: 0 }}
      >
        <div className="flex flex-col gap-2 p-3">
          <div className="flex items-center justify-between gap-2">
            <h2 id={titleId} className="font-medium text-foreground text-sm">
              {step.title}
            </h2>
            <Button
              variant="ghost"
              size="icon-xs"
              onClick={onClose}
              aria-label="End tour"
            >
              <X aria-hidden="true" />
            </Button>
          </div>
          <p id={bodyId} className="text-muted-foreground-strong text-sm">
            {step.body}
          </p>
          <div className="flex items-center justify-between gap-2 pt-1">
            {counter ? (
              <span className="text-muted-foreground text-xs">{counter}</span>
            ) : null}
            <div className="ml-auto flex gap-2">
              {canGoBack ? (
                <Button variant="secondary" size="xs" onClick={onBack}>
                  Back
                </Button>
              ) : null}
              <Button ref={next} size="xs" onClick={onNext}>
                {step.finish ? 'Done' : 'Next'}
              </Button>
            </div>
          </div>
        </div>
      </div>
    </>
  );
}
