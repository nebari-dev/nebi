const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

// Fixed, so the date reads the same in every locale ("2 Sep", not "2 Sept").
const MONTHS = [
  'Jan',
  'Feb',
  'Mar',
  'Apr',
  'May',
  'Jun',
  'Jul',
  'Aug',
  'Sep',
  'Oct',
  'Nov',
  'Dec',
];

const plural = (n: number, unit: string) =>
  `${n} ${unit}${n === 1 ? '' : 's'} ago`;

/**
 * When something happened, as the prototype's lists say it: "just now",
 * "5 minutes ago", "2 hours ago", "yesterday", "3 days ago", and from a week
 * back the date, "12 Nov", with the year when it is not this year
 * ("12 Nov 2025"). A time in the future (a clock ahead of this one) reads
 * "just now".
 */
export function formatAgo(at: string | Date, now: Date = new Date()): string {
  const then = typeof at === 'string' ? new Date(at) : at;
  const diff = now.getTime() - then.getTime();
  if (Number.isNaN(diff)) return '';
  if (diff < MINUTE) return 'just now';
  if (diff < HOUR) return plural(Math.floor(diff / MINUTE), 'minute');
  if (diff < DAY) return plural(Math.floor(diff / HOUR), 'hour');
  const days = Math.floor(diff / DAY);
  if (days === 1) return 'yesterday';
  if (days < 7) return `${days} days ago`;
  const date = `${then.getDate()} ${MONTHS[then.getMonth()]}`;
  return then.getFullYear() === now.getFullYear()
    ? date
    : `${date} ${then.getFullYear()}`;
}
