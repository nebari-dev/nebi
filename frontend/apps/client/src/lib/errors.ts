// What the user reads for an error. One map, ERROR_TEXT, holds a sentence
// for every code the client API answers (internal/client/api/*.go) and
// every code a publication carries (internal/client/sdk/registry); a test
// reads those Go files and fails when a code has no entry here. A code
// the map lacks falls back to the API's message, and for a failed job to
// a sentence that points to its log. Nothing shows a bare HTTP status.
//
// Pages say what failed ("Couldn’t load the projects") and use
// errorText(error) for why. A form puts fieldError(error, field) under
// the field it is about. A failed job's reason is jobErrorText(job).
import { ApiError } from '@/api/errors';
import type { Job } from '@/api/types';

export const ERROR_TEXT: Readonly<Record<string, string>> = {
  // Not an answer of the API: no answer at all.
  network_error:
    'Nebi isn’t answering. Check that it is still running, then try again.',

  // Every route.
  not_found: 'That doesn’t exist any more. It may have been deleted.',
  method_not_allowed: 'Nebi doesn’t accept that request.',
  unauthorized:
    'This session has ended. Open Nebi again from the address it printed.',
  forbidden_host: 'Nebi refused a request for another address.',
  forbidden_origin: 'Nebi refused a request from another page.',
  internal_error: 'Something went wrong in Nebi. Try again.',
  invalid_body: 'Nebi couldn’t read that request.',
  body_too_large: 'That is too large to send.',
  invalid_parameter: 'Nebi doesn’t accept a value in that request.',
  folder_picker_unavailable:
    'Choosing a folder needs the desktop app. Type the path instead.',
  window_unavailable: 'There is no desktop window to show.',
  save_file_unavailable:
    'Saving a file needs the desktop app. Use the download link.',
  window_not_ready: 'The desktop window isn’t open yet. Try again in a moment.',

  // Versions' files.
  invalid_lock: 'This version’s pixi.lock can’t be read.',
  unsupported_lock_version:
    'This version’s pixi.lock is in a format Nebi doesn’t read.',
  files_not_fetched:
    'This version’s files aren’t on this machine yet. Refresh the project, then try again.',

  // Access on the server.
  forbidden: 'You don’t have access to do that on the server.',
  last_owner: 'A project needs an owner. Make someone else an owner first.',

  // Registries and their bundles.
  ambiguous_registry:
    'More than one registry matches. Choose which one to use.',
  reference_not_found: 'Nothing was found at that address in the registry.',
  registry_denied: 'The registry didn’t allow access to that repository.',
  not_nebi_bundle:
    'That isn’t a Nebi environment: it has no pixi.toml or pixi.lock.',
  bundle_too_large: 'That environment’s files are too large.',
  bundle_corrupt: 'The registry sent files that don’t match their checksums.',
  browse_unsupported:
    'This registry can’t be browsed. Enter the full address instead.',
  invalid_registry: 'Check the registry’s name, URL and namespace.',
  secret_store_unavailable: 'Nebi couldn’t read or write its stored secrets.',
  secret_store_not_configured:
    'This machine has no keyring to keep the password in. Set NEBI_SECRETS_KEY, or add the registry without one.',
  secret_key_invalid:
    'NEBI_SECRETS_KEY can’t be used to read the stored secrets.',
  registry_auth_failed:
    'The registry refused the saved credentials. Update them, then try again.',
  registry_unreachable:
    'The registry couldn’t be reached. Check the address and your network.',
  invalid_reference: 'That isn’t a valid repository, tag or address.',

  // Jobs.
  unknown_job: 'That job isn’t on this machine any more.',
  not_cancellable: 'Removing files can’t be stopped part way.',
  project_retired: 'This project is being deleted.',
  runner_closed: 'Nebi is shutting down. Try again once it is running.',

  // Publishing.
  ambiguous_version:
    'More than one version matches. Use more characters of the ID.',
  invalid_request: 'Check the highlighted field.',
  invalid_target: 'Each registry and each address can be used once.',
  reference_taken: 'Another version is already published at that address.',
  already_published: 'This version is already published to that registry.',
  not_published: 'This version isn’t published there.',
  registry_removed: 'The registry was removed, so this can only be forgotten.',
  unpublish_unsupported:
    'This registry doesn’t delete published content. Forget it instead.',

  // The server connection.
  not_connected: 'Connect to a server first.',
  invalid_server_url: 'Enter the server’s address, starting with https://.',
  server_unreachable:
    'Couldn’t reach the server. Check the address and your network, then try again.',
  unsupported_server:
    'The server answered, but it isn’t a Nebi server this app can use.',
  server_auth_required: 'Sign in to the server first.',
  server_auth_not_supported: 'This server doesn’t sign in that way.',
  server_auth_failed: 'This token isn’t valid or has expired. Paste a new one.',
  server_auth_expired: 'Your sign-in to the server has expired. Sign in again.',
  sign_in_not_found: 'That sign-in isn’t waiting any more. Start again.',
  sign_in_denied: 'The sign-in was refused in the browser. Nothing was saved.',
  sign_in_expired: 'The code wasn’t confirmed in time. Nothing was saved.',
  app_stopping: 'Nebi stopped while waiting for the sign-in. Start again.',
  sign_in_approved: 'The sign-in was already approved and is kept.',
  server_error: 'The server ran into a problem. Try again.',
  server_project_not_found: 'That project isn’t on the server.',

  // Projects.
  invalid_name: 'Use letters, numbers, hyphens, underscores or dots.',
  no_platform: 'Choose at least one platform.',
  invalid_manifest: 'The pixi.toml isn’t valid.',
  invalid_tag: 'Tags use letters, numbers, hyphens, underscores or dots.',
  invalid_path: 'A project can’t be created at that path.',
  name_taken: 'A project with that name already exists.',
  path_taken: 'That folder holds another project, or is inside one.',
  path_not_empty: 'That folder already has a pixi.toml.',
  protected_path: 'Nebi won’t use that folder.',
  project_busy: 'This project has a job running. Wait for it, or cancel it.',
  no_versions: 'This project has no version to install.',
  working_copy_modified:
    'The project folder has changes that aren’t in a version.',
  working_copy_missing: 'The project folder is missing.',
  not_installed: 'This project isn’t installed.',
  older_base:
    'This starts from an older version and would leave out later changes.',
  tag_exists: 'That tag already holds something else.',
  lock_stale: 'The pixi.lock doesn’t match the pixi.toml. Run pixi lock first.',
  lock_check_failed: 'pixi couldn’t check the pixi.lock.',
  lock_failed:
    'pixi couldn’t resolve the packages. Check their names and versions.',
  // The prototype's words for a failed install (screens/x16).
  install_failed: 'A package download failed while installing.',
  working_copy_changed:
    'The project files changed while being read. Try again.',

  // Sync with the server.
  not_linked: 'This project isn’t on the server.',
  not_latest: 'There are new versions on the server. Get them first.',
  diverged: 'This project and the server have different new versions.',
  tag_conflict: 'Tags changed here and on the server.',
  nothing_to_push: 'Everything is already on the server.',
  nothing_to_rebase: 'Your versions are already on top of the server’s.',
  version_installed: 'That version is installed. Uninstall it first.',
  version_rejected: 'The server refused a version.',
  server_name_taken: 'A project with that name already exists on the server.',
  server_project_gone: 'This project was deleted from the server.',
  server_denied: 'You don’t have access to this project on the server.',
  concurrent_change: 'The project changed while this ran. Try again.',
  version_on_server: 'That version is on the server.',
  version_published: 'That version is published. Unpublish or forget it first.',
  version_not_head:
    'Another version is based on this one. Delete the newest first.',
  only_version: 'A project needs at least one version.',
  version_server_only: 'That version is only on the server. Get it first.',

  // A publication's error_code (internal/client/sdk/registry); tag_exists,
  // registry_removed and unpublish_unsupported are above.
  auth_failed: 'The registry refused the saved credentials.',
  denied: 'The registry didn’t allow the push.',
  unreachable: 'The registry couldn’t be reached.',
  cancelled: 'The publish was cancelled.',
  interrupted: 'Nebi stopped before the publish finished.',
  failed: 'The registry refused the publish.',
};

function codeAndMessage(error: unknown): { code: string; message: string } {
  if (error instanceof ApiError) {
    return { code: error.code, message: error.message };
  }
  if (error instanceof Error) {
    return { code: '', message: error.message };
  }
  return { code: '', message: '' };
}

/** The sentence for an error: from the map, else the API's message. */
export function errorText(error: unknown): string {
  const { code, message } = codeAndMessage(error);
  return ERROR_TEXT[code] ?? (message || ERROR_TEXT.internal_error);
}

/** The sentence for a code, else the given message. */
export function codeText(code: string | undefined, message?: string): string {
  return (code && ERROR_TEXT[code]) || message || ERROR_TEXT.internal_error;
}

// The codes that are about one field of a form, and the field: a form
// shows these under the field rather than in a banner.
const FIELD_CODES: Readonly<Record<string, string>> = {
  invalid_name: 'name',
  name_taken: 'name',
  invalid_path: 'path',
  path_taken: 'path',
  path_not_empty: 'path',
  protected_path: 'path',
  server_name_taken: 'server_name',
  invalid_server_url: 'url',
  server_auth_failed: 'token',
  invalid_tag: 'tag',
  invalid_registry: 'url',
  invalid_reference: 'reference',
};

/**
 * The text to show under a form's field for an error, or undefined when
 * the error is not about that field. invalid_request names its field in
 * details.field; the other field codes always mean one field.
 */
export function fieldError(error: unknown, field: string): string | undefined {
  if (!(error instanceof ApiError)) return undefined;
  const target =
    typeof error.details.field === 'string'
      ? error.details.field
      : FIELD_CODES[error.code];
  if (target !== field) return undefined;
  if (error.code === 'invalid_request' || error.code === 'invalid_parameter') {
    return error.message || ERROR_TEXT[error.code];
  }
  return errorText(error);
}

/** A failed job's reason when its error_code says nothing the map knows. */
export const JOB_FAILED_TEXT =
  'This job couldn’t be completed successfully. Please see logs for details.';

/**
 * Why a failed job failed, in the user's words: the text of its
 * error_code, else the prototype's sentence that points to the log. The
 * job's own message is the backend's words: the job's page puts it in the
 * log, never in a banner or a toast. error_details, when a screen needs
 * them (the missing versions of not_latest, say), are the job's; this
 * returns the sentence.
 */
export function jobErrorText(job: Pick<Job, 'error_code'>): string {
  return (job.error_code && ERROR_TEXT[job.error_code]) || JOB_FAILED_TEXT;
}
