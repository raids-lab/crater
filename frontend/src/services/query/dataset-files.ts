export interface DatasetDirectory {
  id: number
  root: string
  path: string
}

export function datasetFilesLocation(id: number, root: string, directory?: DatasetDirectory) {
  const pathname = directory?.id === id && directory.root === root ? directory.path : ''
  return { pathname, queryKey: ['datasetfiles', id, root, pathname] as const }
}
