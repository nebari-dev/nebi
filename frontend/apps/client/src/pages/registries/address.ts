import type { Registry } from '@/api/registries';

/** A registry's address as it was added: http:// for plain HTTP, the namespace after the host. */
export function addressOf(
  registry: Pick<Registry, 'host' | 'namespace' | 'plain_http'>,
): string {
  const scheme = registry.plain_http ? 'http://' : '';
  const namespace = registry.namespace ? `/${registry.namespace}` : '';
  return `${scheme}${registry.host ?? ''}${namespace}`;
}
