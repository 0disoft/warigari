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
