import type { components } from './schema.gen';

/** A code of the API's ErrorCode, or one a newer server added. */
export type ErrorCode =
  | components['schemas']['ErrorCode']
  // The request did not get an answer in the API's error format: the
  // network failed or something in between answered.
  | 'network_error'
  | (string & {});

/**
 * The one error every API call throws: the API's refusal
 * `{"error": {"code", "message", "details"}}` with its HTTP status, or a
 * `network_error` when there was no such answer.
 */
export class ApiError extends Error {
  readonly status: number;
  readonly code: ErrorCode;
  readonly details: Record<string, unknown>;

  constructor(
    status: number,
    code: ErrorCode,
    message: string,
    details: Record<string, unknown> = {},
  ) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.details = details;
  }

  /** Reads the refusal in a response that is not ok. */
  static async fromResponse(response: Response): Promise<ApiError> {
    try {
      const body = (await response.json()) as Partial<
        components['schemas']['ErrorResponse']
      >;
      const error = body?.error;
      if (error && typeof error.code === 'string') {
        return new ApiError(
          response.status,
          error.code,
          typeof error.message === 'string' ? error.message : '',
          error.details && typeof error.details === 'object'
            ? (error.details as Record<string, unknown>)
            : {},
        );
      }
    } catch {
      // Not JSON: fall through.
    }
    return new ApiError(
      response.status,
      'network_error',
      `The server answered ${response.status}.`,
    );
  }
}

export function isApiError(error: unknown): error is ApiError {
  return error instanceof ApiError;
}

/** What to tell the user for a refusal: a sentence per error code. */
export type RefusalMessages = Partial<Record<ErrorCode, string>>;

/** The sentences every screen shares; a screen overrides the codes it knows better. */
const COMMON_MESSAGES: RefusalMessages = {
  network_error:
    'The server could not be reached. Check your network, then try again.',
  unauthorized: 'Your sign-in expired. Sign in again.',
  forbidden: 'You don’t have access to do this.',
  not_found: 'It is no longer on the server.',
  identity_provider_unavailable:
    'The server can’t check sign-ins right now. Try again in a moment.',
  database_unavailable: 'The server is busy. Try again in a moment.',
};

/**
 * The sentence to show for an error a call threw: the screen's own for its
 * code, else the common one, else a generic one. Never the server's message,
 * which is written for developers and may change.
 */
export function refusalMessage(
  error: unknown,
  messages: RefusalMessages = {},
): string {
  if (isApiError(error)) {
    const message = messages[error.code] ?? COMMON_MESSAGES[error.code];
    if (message) return message;
  }
  return 'Something went wrong on the server. Try again.';
}

/** Refusals of DELETE /projects/{id}. */
export const DELETE_PROJECT_MESSAGES: RefusalMessages = {
  forbidden:
    'Only an owner of this project or a server admin can delete it from the server.',
  not_found: 'This project is no longer on the server.',
};
