import { QueryClient } from '@tanstack/react-query'

export function testQueryClient(t, options) {
  const client = new QueryClient(options)
  t.after(() => client.clear())
  return client
}
