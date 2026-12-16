// Test data of this part, after the prototype's sample: Project_1, its
// version “Swapped tensorflow for scikit-learn” (b6a9d13), and three
// registries, GitHub Container Registry holding the version as :stable.
import type { Publication, Registry } from './plan';

export const PROJECT_ID = 'p-1';
export const VERSION_ID = `b6a9d13${'0'.repeat(57)}`;

export const version = {
  id: VERSION_ID,
  project_id: PROJECT_ID,
  description: 'Swapped tensorflow for scikit-learn',
  author: 'sam.garcia',
  created_at: '2026-12-02T10:00:00Z',
  tags: ['stable'],
  installed: false,
  origin: 'created',
  server_tags: [],
  server_publications: [],
};

export const ghcr: Registry = {
  id: 'r-ghcr',
  name: 'GitHub Container Registry',
  host: 'ghcr.io',
  namespace: 'example-org',
  username: 'sam',
  has_secret: true,
  plain_http: false,
  unpublish: 'unknown',
};

export const quay: Registry = {
  id: 'r-quay',
  name: 'Quay',
  host: 'quay.io',
  namespace: 'nebari',
  username: '',
  has_secret: false,
  plain_http: false,
  unpublish: 'unknown',
};

export const harbor: Registry = {
  id: 'r-harbor',
  name: 'Internal Harbor',
  host: 'harbor.example.com',
  namespace: 'ml',
  username: 'robot',
  has_secret: true,
  plain_http: false,
  unpublish: 'unsupported',
};

/** In the API's order: by name. */
export const registries = [ghcr, harbor, quay];

export const defaults = {
  version_id: VERSION_ID,
  targets: [
    {
      registry_id: 'r-ghcr',
      repository: 'example-org/project_1',
      tag: 'stable',
    },
    { registry_id: 'r-harbor', repository: 'ml/project_1', tag: 'b6a9d13' },
    { registry_id: 'r-quay', repository: 'nebari/project_1', tag: 'b6a9d13' },
  ],
};

export function publication(over: Partial<Publication> = {}): Publication {
  return {
    id: 'pub-ghcr',
    version_id: VERSION_ID,
    registry_id: 'r-ghcr',
    host: 'ghcr.io',
    repository: 'example-org/project_1',
    tag: 'stable',
    digest: 'sha256:abc',
    status: 'published',
    error_code: '',
    error: '',
    ...over,
  };
}

export function job(over: Record<string, unknown> = {}) {
  return {
    id: 'job-1',
    type: 'publish',
    status: 'running',
    project_id: PROJECT_ID,
    project_name: 'Project_1',
    ...over,
  };
}
