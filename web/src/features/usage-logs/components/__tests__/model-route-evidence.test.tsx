/*
Copyright (C) 2026 ForceMind

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { render, screen } from '@testing-library/react'
import { describe, expect, test } from 'vitest'

import type { UsageLog } from '../../data/schema'
import { DetailsDialog } from '../dialogs/details-dialog'

const log: UsageLog = {
  id: 1,
  user_id: 2,
  created_at: 1756560000,
  type: 5,
  content: '',
  username: 'user',
  token_name: 'key',
  model_name: 'public',
  quota: 0,
  prompt_tokens: 0,
  completion_tokens: 0,
  use_time: 1,
  is_stream: false,
  channel: 3,
  channel_name: 'Test',
  token_id: 4,
  group: 'default',
  ip: '',
  request_id: '',
  upstream_request_id: '',
  other: JSON.stringify({
    admin_info: {
      model_audit: {
        requested: 'public',
        sent: 'wire-model',
        returned: 'upstream-declaration',
        model_consistency: 'mismatch',
        route: { channel_id: 3, name: 'synthetic-route', group: 'default', kind: 'switched' },
        codex: { channel_id: 3, binding: 'switched', prefix_injected: true },
      },
      model_route: {
        requested_model: 'public',
        upstream_model: 'private-target',
        endpoint: '/v1/responses',
        reason: 'explicit_exact',
        channel_id: 3,
        config_digest: 'config-evidence',
      },
    },
  }),
}
describe('actual model route evidence', () => {
  test.each([2, 5])(
    'administrator sees recorded target endpoint reason and configuration for log type %s',
    (type) => {
      render(
        <DetailsDialog
          log={{ ...log, type }}
          isAdmin
          open
          onOpenChange={() => {}}
        />
      )
      expect(screen.getByText('Model routing')).toBeInTheDocument()
      expect(screen.getByText('wire-model')).toBeInTheDocument()
      expect(screen.getByText('upstream-declaration')).toBeInTheDocument()
      expect(screen.getByText('Inconsistent')).toBeInTheDocument()
      expect(screen.getByRole('heading', { name: 'Why channel #3?' })).toBeInTheDocument()
      expect(screen.getByText('Switched before dispatch')).toBeInTheDocument()
      expect(screen.getByText(/synthetic-route/)).toBeInTheDocument()
      expect(screen.queryByRole('list', { name: 'Candidates at dispatch' })).not.toBeInTheDocument()
      const affinity = screen.getByRole('heading', { name: 'Channel Affinity' }).closest('section')
      expect(affinity).toHaveTextContent('#3 · Codex')
      expect(affinity).toHaveTextContent('Session bindingRebound')
      expect(affinity).toHaveTextContent('Account switchSwitched')
      expect(affinity).toHaveTextContent('Cache prefixInjected')
      expect(screen.getByText('Switched')).toHaveClass('wrap-anywhere')
      expect(screen.getByText('Actual route evidence')).toBeInTheDocument()
      expect(screen.getByText('private-target')).toBeInTheDocument()
      expect(screen.getByText('/v1/responses')).toBeInTheDocument()
      expect(screen.getByText('explicit_exact')).toBeInTheDocument()
      expect(screen.getByText('config-evidence')).toBeInTheDocument()
    }
  )
  test('current dispatch shows key scope without inferring a hit or a prefix', () => {
    const other = JSON.stringify({
      admin_info: {
        model_audit: {
          requested: 'public',
          sent: 'wire-model',
          model_consistency: 'missing',
          codex: { channel_id: 3, binding: 'switched', cache_key_scoped: true },
        },
      },
    })
    render(<DetailsDialog log={{ ...log, other }} isAdmin open onOpenChange={() => {}} />)
    const panel = screen.getByText('Cache key').closest('section')
    expect(panel).toHaveTextContent('Cache keyScoped to account and session')
    expect(panel).toHaveTextContent('Check the returned usage for cache hits.')
    expect(panel).not.toHaveTextContent('Cache prefix')
    expect(panel).toHaveTextContent('Account switchSwitched')
  })
  test('legacy logs do not infer dispatch from a model mapping', () => {
    render(
      <DetailsDialog
        log={{ ...log, other: JSON.stringify({
          is_model_mapped: true,
          upstream_model_name: 'mapped',
          admin_info: { codex_session: { switched: false, key_fp: 'private-fingerprint' } },
        }) }}
        isAdmin
        open
        onOpenChange={() => {}}
      />
    )
    const panel = screen.getByText('Model routing').closest('section')
    expect(panel).toHaveTextContent('Not recorded')
    expect(panel).toHaveTextContent('Model sent upstream—')
    expect(panel).toHaveTextContent('Upstream response model—')
    expect(panel).not.toHaveTextContent('mapped')
    expect(panel).toHaveTextContent('Actual channelNot recorded')
    expect(panel).toHaveTextContent('Account switchNot recorded')
    expect(panel).toHaveTextContent('Cache prefixNot recorded')
    expect(panel).not.toHaveTextContent('private-fingerprint')
  })
  test('nonadministrator never sees admin route evidence even if response contains it', () => {
    render(
      <DetailsDialog log={log} isAdmin={false} open onOpenChange={() => {}} />
    )
    expect(screen.queryByText('Actual route evidence')).not.toBeInTheDocument()
    expect(screen.queryByText(/synthetic-route/)).not.toBeInTheDocument()
    expect(screen.queryByText('Switched before dispatch')).not.toBeInTheDocument()
    expect(screen.queryByText('Model routing')).not.toBeInTheDocument()
    expect(screen.queryByText('Channel Affinity')).not.toBeInTheDocument()
    expect(screen.queryByText('Switched')).not.toBeInTheDocument()
    expect(screen.queryByText('wire-model')).not.toBeInTheDocument()
    expect(screen.queryByText('upstream-declaration')).not.toBeInTheDocument()
    expect(screen.queryByText('private-target')).not.toBeInTheDocument()
    expect(screen.queryByText('config-evidence')).not.toBeInTheDocument()
  })
})
