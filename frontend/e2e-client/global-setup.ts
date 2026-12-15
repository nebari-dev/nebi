// Starts the team server and a real nebi-web, on an empty data directory,
// before the client app's end-to-end tests, and stops them after.
import { startAll, stopAll } from './processes';

export default async function globalSetup() {
  await startAll();
  return async () => {
    await stopAll();
  };
}
