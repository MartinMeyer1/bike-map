import { referencedFiles } from './store';

/* The archives, in the origin private file system (OPFS). */

async function root(): Promise<FileSystemDirectoryHandle> {
  return navigator.storage.getDirectory();
}

export async function openFile(name: string): Promise<File> {
  return (await (await root()).getFileHandle(name)).getFile();
}

/**
 * Deletes the files of these kinds (name prefixes) that the state no longer
 * points to: replaced archives, and the partial file of a failed download.
 * Kinds keep a trail sync from deleting an area download in progress.
 */
export async function removeUnreferenced(kinds: string[]): Promise<void> {
  const dir = await root();
  const keep = referencedFiles();
  const names: string[] = [];
  // keys() is missing from the DOM types TypeScript ships.
  for await (const name of (dir as unknown as { keys(): AsyncIterable<string> }).keys()) {
    names.push(name);
  }
  for (const name of names) {
    if (kinds.some((kind) => name.startsWith(`${kind}-`)) && !keep.includes(name)) {
      await dir.removeEntry(name).catch(() => {});
    }
  }
}

/** A new, never used file name for an archive of this kind. */
export function newName(kind: string): string {
  return `${kind}-${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}.pmtiles`;
}
