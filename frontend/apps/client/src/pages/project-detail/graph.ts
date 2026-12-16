import { isUnpushed as isUnpushedVersion, type PageVersion } from './model';

// The graph gutter, as the prototype draws it: one dot per version joined
// by a line; a version that is not pushed is a hollow primary dot with a
// dashed line. When there are versions on the server only and versions not
// pushed, the unpushed ones get a second lane on the right, which joins
// the line at the first version on both sides. In a project with no
// server link nothing is pushed, so every dot is hollow and every line
// dashed, as the prototype draws it (its serverVersion == null).

export type Line = 'solid' | 'dashed' | null;

export interface GraphNode {
  lanes: 1 | 2;
  dotLane: 0 | 1;
  hollow: boolean;
  above: Line;
  below: Line;
  /** The other lane's line passing by this row. */
  pass: Line;
  /** The unpushed lane joins this row's dot. */
  join: boolean;
}

export function buildGraph(
  versions: PageVersion[],
  linked = true,
): Map<string, GraphNode> {
  const isUnpushed = (v: PageVersion) => !linked || isUnpushedVersion(v);
  const unpushed = versions.filter(isUnpushed).length;
  const serverOnly = versions.filter(
    (v) => v.sync_state === 'server_only',
  ).length;
  const split = unpushed > 0 && serverOnly > 0;
  const out = new Map<string, GraphNode>();
  versions.forEach((v, i) => {
    const prev = versions[i - 1];
    const next = versions[i + 1];
    let node: GraphNode;
    if (!split) {
      node = {
        lanes: 1,
        dotLane: 0,
        hollow: isUnpushed(v),
        join: false,
        pass: null,
        above: prev ? (isUnpushed(prev) ? 'dashed' : 'solid') : null,
        below: next ? (isUnpushed(v) ? 'dashed' : 'solid') : null,
      };
    } else if (isUnpushed(v)) {
      node = {
        lanes: 2,
        dotLane: 1,
        hollow: true,
        join: false,
        pass: null,
        above: i > 0 ? 'dashed' : null,
        below: 'dashed',
      };
    } else if (v.sync_state === 'server_only') {
      node = {
        lanes: 2,
        dotLane: 0,
        hollow: false,
        join: false,
        pass: 'dashed',
        above: i > unpushed ? 'solid' : null,
        below: 'solid',
      };
    } else {
      const first = i === unpushed + serverOnly;
      node = {
        lanes: 2,
        dotLane: 0,
        hollow: false,
        join: first,
        pass: null,
        above: 'solid',
        below: next ? 'solid' : null,
      };
    }
    out.set(v.id, node);
  });
  return out;
}
