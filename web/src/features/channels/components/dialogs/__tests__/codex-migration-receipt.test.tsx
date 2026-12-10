import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'

import { CodexMigrationExportDialog } from '../codex-migration-export-dialog'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  startVerification: vi.fn(),
}))

vi.mock('@/lib/api', () => ({ api: { get: mocks.get, post: mocks.post } }))
vi.mock('@/features/auth/secure-verification', () => ({
  SecureVerificationDialog: () => null,
  useSecureVerification: () => ({
    open: false,
    state: { loading: false },
    startVerification: mocks.startVerification,
  }),
}))

const expiredBatch = {
  package_id: 'synthetic-package',
  state: 'expired',
  expires_at: 1,
  ciphertext_sha256: 'f'.repeat(64),
  channels: [
    { channel_id: 1, receipt_state: 'taken_over' },
    { channel_id: 2, receipt_state: 'unknown' },
  ],
}

const resolvedBatch = {
  ...expiredBatch,
  channels: [
    expiredBatch.channels[0],
    { channel_id: 2, receipt_state: 'not_taken_over' },
  ],
}

afterEach(() => {
  sessionStorage.clear()
  vi.resetAllMocks()
  vi.unstubAllGlobals()
})

function openReceiptDialog() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  sessionStorage.setItem('myapi:codex-migration:12', 'synthetic-request')
  mocks.get.mockResolvedValue({ data: { success: true, data: expiredBatch } })
  vi.stubGlobal('crypto', {
    subtle: { digest: vi.fn().mockResolvedValue(new Uint8Array(32).fill(7).buffer) },
  })
  render(
    <QueryClientProvider client={client}>
      <CodexMigrationExportDialog open actorID={12} onOpenChange={vi.fn()} />
    </QueryClientProvider>
  )
}

function selectReceipt(contents: string) {
  const bytes = new TextEncoder().encode(contents)
  const file = new File([bytes], 'receipt.json', { type: 'application/json' })
  Object.defineProperty(file, 'arrayBuffer', {
    value: vi.fn().mockResolvedValue(bytes.buffer),
  })
  fireEvent.change(screen.getByLabelText('Choose receipt file'), {
    target: { files: [file] },
  })
  return bytes.buffer
}

test('binds confirmation to the raw receipt and applies the response after package expiry', async () => {
  openReceiptDialog()
  expect(await screen.findByText(expiredBatch.ciphertext_sha256)).toBeVisible()
  expect(screen.queryByRole('button', { name: 'Download encrypted package' })).toBeNull()
  expect(screen.getByText('Awaiting confirmation · remains paused')).toBeVisible()

  const raw = selectReceipt('{"version":1}\n')
  const apply = screen.getByRole('button', { name: 'Verify and apply receipt' })
  await waitFor(() => expect(apply).toBeEnabled())
  fireEvent.click(apply)
  await waitFor(() => expect(mocks.startVerification).toHaveBeenCalledOnce())
  expect(mocks.post).not.toHaveBeenCalled()
  expect(mocks.startVerification.mock.calls[0][1]).toMatchObject({
    scope: `channel.codex.migration:${'07'.repeat(32)}`,
  })

  mocks.post.mockResolvedValue({ data: { success: true, data: resolvedBatch } })
  await act(async () => {
    await mocks.startVerification.mock.calls[0][0]('synthetic-proof')
  })
  expect(await screen.findByText('Migration pause released')).toBeVisible()
  expect(screen.getByText('Taken over · MyAPI stays paused')).toBeVisible()
  expect(mocks.post).toHaveBeenCalledOnce()
  expect(mocks.post).toHaveBeenCalledWith(
    '/api/channel/codex-migration/exports/synthetic-package/receipt',
    raw,
    expect.objectContaining({
      headers: { 'Content-Type': 'application/json', 'X-Security-Proof': 'synthetic-proof' },
      skipAuthRefresh: true,
    })
  )
})

test('rejects an empty file and reads back the same batch after a lost response', async () => {
  openReceiptDialog()
  await screen.findByText('Migration receipt')
  const apply = screen.getByRole('button', { name: 'Verify and apply receipt' })
  selectReceipt('')
  expect(await screen.findByText('Choose a readable receipt file up to 32 KiB.')).toBeVisible()
  expect(apply).toBeDisabled()
  expect(mocks.post).not.toHaveBeenCalled()

  selectReceipt('{"version":1}')
  await waitFor(() => expect(apply).toBeEnabled())
  mocks.startVerification.mockImplementation(
    (submit) => submit('synthetic-proof')
  )
  mocks.post.mockRejectedValueOnce(new Error('connection closed'))
  fireEvent.click(apply)
  expect(await screen.findByText('Check this batch before applying the receipt again.')).toBeVisible()
  expect(apply).toBeDisabled()
  expect(screen.getByText('Awaiting confirmation · remains paused')).toBeVisible()

  mocks.get.mockResolvedValue({ data: { success: true, data: resolvedBatch } })
  fireEvent.click(screen.getByRole('button', { name: 'Check batch status' }))
  expect(await screen.findByText('Migration pause released')).toBeVisible()
  expect(mocks.get).toHaveBeenLastCalledWith(
    '/api/channel/codex-migration/exports',
    expect.objectContaining({ params: { request_id: 'synthetic-request' } })
  )
  expect(mocks.post).toHaveBeenCalledOnce()
})
