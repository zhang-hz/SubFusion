import { ApiError } from '../api/client'
import type { Diagnostic } from '../api/types'

/** 将任意查询/变更错误转成可展示文案；保留管理 API 的 code 便于诊断。 */
export function errorMessage(error: unknown): string {
  if (error instanceof ApiError) {
    return error.code === 'NETWORK' ? error.message : `${error.message}（${error.code}）`
  }
  if (error instanceof Error) {
    return error.message
  }
  if (typeof error === 'string') {
    return error
  }
  return '未知错误'
}

/** 字段级/诊断级错误细节；非 ApiError 返回空数组。 */
export function errorDetails(error: unknown): Diagnostic[] {
  return error instanceof ApiError ? error.details : []
}

export function isApiError(error: unknown): error is ApiError {
  return error instanceof ApiError
}
