/*
Copyright (C) 2026 ForceMind

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { useQuery } from '@tanstack/react-query'
import { fireEvent, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { useDataTable } from '@/components/data-table'
import { useMediaQuery } from '@/hooks'

import { UsageLogsTable } from '../usage-logs-table'

vi.mock('@tanstack/react-query', () => ({
  useQuery: vi.fn(),
}))

vi.mock('@tanstack/react-router', () => ({
  useLocation: () => undefined,
  getRouteApi: () => ({
    useSearch: () => ({}),
    useNavigate: () => vi.fn(),
  }),
}))

vi.mock('@/hooks', () => ({
  useMediaQuery: vi.fn(() => false),
}))

vi.mock('@/hooks/use-table-url-state', () => ({
  useTableUrlState: () => ({
    columnFilters: [],
    onColumnFiltersChange: vi.fn(),
    pagination: { pageIndex: 0, pageSize: 20 },
    onPaginationChange: vi.fn(),
    ensurePageInRange: vi.fn(),
  }),
}))

vi.mock('@/components/data-table', () => ({
  DataTablePage: (props: {
    emptyTitle?: ReactNode
    emptyDescription?: ReactNode
    emptyAction?: ReactNode
    fixedHeight?: boolean
    className?: string
    tableClassName?: string
    mobile?: ReactNode
  }) => (
    <div data-testid='data-table-page' className={props.className}>
      {props.fixedHeight === false ? (
        props.mobile
      ) : (
        <>
          <div className={props.tableClassName}>{props.emptyTitle}</div>
          <div>{props.emptyDescription}</div>
          {props.emptyAction}
        </>
      )}
    </div>
  ),
  DataTableRow: () => null,
  useDataTable: vi.fn(() => ({ table: {} })),
}))

vi.mock('@/components/error-state', () => ({
  ErrorState: (props: {
    title?: string
    description?: string
    onRetry?: () => void
  }) => (
    <section>
      <h2>{props.title}</h2>
      <p>{props.description}</p>
      {props.onRetry != null && (
        <button type='button' onClick={props.onRetry}>
          Retry
        </button>
      )}
    </section>
  ),
}))

vi.mock('@/components/ui/button', () => ({
  Button: (props: { children?: ReactNode; onClick?: () => void }) => (
    <button type='button' onClick={props.onClick}>
      {props.children}
    </button>
  ),
}))

vi.mock('../usage-logs-provider', () => ({
  useLogMoneyVisibility: () => true,
  useLogsViewScope: () => ({ isAdminView: false }),
}))

vi.mock('../lib/columns', () => ({
  useColumnsByCategory: () => [],
}))

vi.mock('../lib/format', () => ({
  parseLogOther: () => null,
}))

vi.mock('../lib/utils', () => ({
  fetchLogsByCategory: vi.fn(),
  isCompletedUsageReview: () => false,
}))

vi.mock('../common-logs-filter-bar', () => ({
  CommonLogsFilterBar: () => null,
}))

vi.mock('../task-logs-filter-bar', () => ({
  TaskLogsFilterBar: () => null,
}))

vi.mock('../usage-logs-mobile-card', () => ({
  UsageLogsMobileList: () => null,
}))

function mockQuery(
  data: { items: Array<Record<string, unknown>> } | undefined = undefined,
  error = new Error('upstream unavailable')
) {
  const refetch = vi.fn()
  vi.mocked(useQuery).mockReturnValue({
    data,
    error,
    isError: true,
    isLoading: false,
    isFetching: false,
    refetch,
  } as never)
  return refetch
}

describe('usage logs table error state', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(useMediaQuery).mockReturnValue(false)
  })

  test('desktop keeps scrollable space for rows when filters fill the viewport', () => {
    mockQuery()
    render(<UsageLogsTable logCategory='common' />)

    expect(screen.getByTestId('data-table-page')).toHaveClass('overflow-y-auto')
    expect(screen.getByText('Failed to load logs')).toHaveClass('min-h-56')
  })

  test('shows a non-401 load error and retries from the desktop empty state', () => {
    const refetch = mockQuery()

    render(<UsageLogsTable logCategory='common' />)

    expect(screen.getByText('Failed to load logs')).toBeInTheDocument()
    expect(screen.getByText('upstream unavailable')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(refetch).toHaveBeenCalledTimes(1)
  })

  test('does not pass stale desktop rows to the table after a refetch error', () => {
    mockQuery({ items: [{ id: 'stale-log' }] })

    render(<UsageLogsTable logCategory='common' />)

    expect(vi.mocked(useDataTable)).toHaveBeenCalledWith(
      expect.objectContaining({ data: [] })
    )
  })

  test('keeps the same error and retry action visible on mobile', () => {
    const refetch = mockQuery()
    vi.mocked(useMediaQuery).mockReturnValue(true)

    render(<UsageLogsTable logCategory='common' />)
    expect(screen.getByTestId('data-table-page')).not.toHaveClass('overflow-y-auto')

    expect(screen.getByText('Failed to load logs')).toBeInTheDocument()
    expect(screen.getByText('upstream unavailable')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(refetch).toHaveBeenCalledTimes(1)
  })
})
