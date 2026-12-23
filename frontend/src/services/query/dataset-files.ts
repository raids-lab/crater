export interface DatasetDirectory {
  id: number
  root: string
  path: string
}

export function datasetFilesLocation(
  id: number,
  root: string,
  updatedAt: string | undefined,
  directory?: DatasetDirectory
) {
  const pathname = directory?.id === id && directory.root === root ? directory.path : ''
  // The file endpoint resolves the registration by ID. The server timestamp prevents
  // an old request from being reused after the dataset has moved back to the same root.
  return { pathname, queryKey: ['datasetfiles', id, root, pathname, updatedAt] as const }
}
