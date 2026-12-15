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
