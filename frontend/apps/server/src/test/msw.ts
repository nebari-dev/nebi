import { setupServer } from 'msw/node';

/** The MSW server of the tests; each test adds the handlers it needs. */
export const server = setupServer();
