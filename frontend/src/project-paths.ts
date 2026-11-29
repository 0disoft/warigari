export interface CloneResult {
  items: { entityId: string; status: string }[];
  plan?: {
    command?: string;
    root?: string;
    targets: { path: string; repository: { id: string } }[];
  };
}

export function localPath(root: string, relative: string) {
  const separator = root.includes('\\') ? '\\' : '/';
  return root.replace(/[\\/]+$/, '') + separator + relative.replaceAll('/', separator);
}

export function githubCloneIdentity(value: string) {
  const text = value.trim();
  const remote = /^(?:https:\/\/github\.com\/|ssh:\/\/git@github\.com\/|git@github\.com:)([^?#]+)$/i.exec(text);
  const identity = remote ? remote[1].replace(/\/$/, '').replace(/\.git$/i, '') : text;
  const match = /^([a-z0-9][a-z0-9-]{0,38})\/([a-z0-9_.-]{1,100})$/i.exec(identity);
  if (!match || match[2] === '.' || match[2] === '..') return null;
  return { identity, name: match[2] };
}
