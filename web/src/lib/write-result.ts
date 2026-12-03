import { isAxiosError } from 'axios'

export function isWriteResponseUnconfirmed(response: unknown): boolean {
  if (typeof response !== 'object' || response === null) return true
  if (!('success' in response) || typeof response.success !== 'boolean') return true
  return 'code' in response && response.code === 'write_result_unknown'
}

export function isWriteErrorUnconfirmed(error: unknown): boolean {
  if (!isAxiosError(error)) return true
  const status = error.response?.status
  return status === undefined || status < 400 || status === 408 || status === 499 || status >= 500
}
