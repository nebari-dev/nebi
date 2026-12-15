// When a version was made, as the prototype's version rows write it:
// "just now", "5 min ago" and "2 h ago" within a day, else "15 Dec", with
// the year when it is not this year's.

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

export function formatWhen(iso: string | undefined, now = new Date()): string {
  if (!iso) return '';
  const when = new Date(iso);
  if (Number.isNaN(when.getTime())) return '';
  const minutes = (now.getTime() - when.getTime()) / 60_000;
  if (minutes >= 0 && minutes < 1) return 'just now';
  if (minutes >= 0 && minutes < 60) return `${Math.round(minutes)} min ago`;
  if (minutes >= 0 && minutes < 24 * 60) {
    return `${Math.round(minutes / 60)} h ago`;
  }
  const day = `${when.getDate()} ${MONTHS[when.getMonth()]}`;
  return when.getFullYear() === now.getFullYear()
    ? day
    : `${day} ${when.getFullYear()}`;
}
