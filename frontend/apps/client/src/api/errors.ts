import type { Schemas } from './types';

/**
 * The one error every API call throws: the client API's refusal
 * `{"error": {"code", "message", "details"}}` with its HTTP status, or a
 * `network_error` when there was no such answer (the process stopped, or
 * something in between answered). What the user sees for it comes from
 * errorText() in src/lib/errors.ts, never from the status.
 */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly details: Record<string, unknown>;

  constructor(
    status: number,
    code: string,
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
        Schemas['api.ErrorResponse']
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
      `Nebi answered ${response.status}.`,
    );
  }
}

export function isApiError(error: unknown): error is ApiError {
  return error instanceof ApiError;
}
