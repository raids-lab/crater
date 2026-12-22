import { z } from 'zod'

export const datasetFieldsSchema = z.object({
  datasetName: z
    .string()
    .min(1, {
      message: '名称不能为空',
    })
    .max(256, {
      message: '名称最多包含 256 个字符',
    }),
  describe: z.string(),
  url: z.string(),
  tags: z
    .array(
      z.object({
        value: z.string(),
      })
    )
    .optional(),
  weburl: z.string(),
})

export type DatasetFieldsValues = z.infer<typeof datasetFieldsSchema>
