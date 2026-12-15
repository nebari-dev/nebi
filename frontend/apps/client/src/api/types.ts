// Types of the client API, read from the generated schema.gen.ts
// (npm run generate:client-types; never edit it, never write an API type
// by hand). A field the API renames makes every use of it fail tsc.
import type { components, paths } from './schema.gen';

/** The schemas of the spec, by their name in it: Schemas['api.Job']. */
export type Schemas = components['schemas'];

/** A path of the client API, under /api/v1: '/projects/{id}'. */
export type ApiPath = keyof paths;

type Method = 'get' | 'post' | 'put' | 'patch' | 'delete';

type Operation<P extends ApiPath, M extends Method> = NonNullable<paths[P][M]>;

/** The query parameters of an operation. */
export type QueryOf<P extends ApiPath, M extends Method> =
  Operation<P, M> extends { parameters: { query?: infer Q } }
    ? NonNullable<Q>
    : never;

/** The JSON body of an operation's request. */
export type BodyOf<P extends ApiPath, M extends Method> =
  Operation<P, M> extends {
    requestBody?: { content: { 'application/json': infer B } };
  }
    ? B
    : never;

/** The JSON body of an operation's response with status S. */
export type ResponseOf<P extends ApiPath, M extends Method, S extends number> =
  Operation<P, M> extends {
    responses: { [K in S]: { content: { 'application/json': infer R } } };
  }
    ? R
    : never;

/** The path parameters of an operation, such as { id: string }. */
export type PathParamsOf<P extends ApiPath, M extends Method> =
  Operation<P, M> extends { parameters: { path: infer T } } ? T : never;

// The resources' types, under the names the app uses.
export type Job = Schemas['api.Job'];
export type JobStatus = NonNullable<Job['status']>;
export type JobType = NonNullable<Job['type']>;
export type ProjectSummary = Schemas['api.ProjectSummary'];
export type ProjectDetail = Schemas['api.ProjectDetail'];
export type Version = Schemas['api.Version'];
export type VersionBrief = Schemas['api.VersionBrief'];
export type ServerStatus = Schemas['api.ServerStatus'];
export type ServerConnection = Schemas['api.ServerConnection'];
export type Capabilities = Schemas['api.CapabilitiesResponse'];
