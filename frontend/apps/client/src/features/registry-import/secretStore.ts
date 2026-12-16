// What the registry forms say about the password or token, by where the
// process keeps secrets (secret_store of GET /registries).
import type { Schemas } from '@/api/types';

export type SecretStore = NonNullable<
  Schemas['api.RegistryList']['secret_store']
>;

export const SECRET_HINT: Record<SecretStore, string> = {
  keyring: 'Kept in this computer’s keyring. Nebi never shows it again.',
  encrypted_file:
    'Kept encrypted in Nebi’s data folder. Nebi never shows it again.',
  none: 'Passwords can’t be saved on this machine until NEBI_SECRETS_KEY is set. Without one, only public repositories can be read.',
};

/** The words for where secrets are kept, under the registries table. */
export const SECRET_STORE_TEXT: Record<SecretStore, string> = {
  keyring: 'Passwords and tokens are kept in this computer’s keyring.',
  encrypted_file:
    'Passwords and tokens are kept encrypted in Nebi’s data folder.',
  none: 'Passwords and tokens can’t be saved on this machine until NEBI_SECRETS_KEY is set.',
};
