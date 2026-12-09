import { describe, it, expect, vi } from 'vitest'
import { createWorkspaceWriter } from './workspace-writer.js'

describe('workspace snapshot writer', () => {
  it('serializes requests and coalesces waiting snapshots without losing the latest state', async () => {
    let finish
    const send = vi.fn().mockImplementationOnce(() => new Promise(resolve => { finish = resolve })).mockResolvedValue({})
    const writer = createWorkspaceWriter(send)
    writer.enqueue({ value: 1 })
    writer.enqueue({ value: 2 })
    writer.enqueue({ value: 3 })
    expect(send).toHaveBeenCalledTimes(1)
    finish()
    await writer.flush()
    expect(send.mock.calls.map(([value]) => value.value)).toEqual([1, 3])
  })
  it('retains the newest snapshot on failure and retries it explicitly', async () => {
    const error = vi.fn()
    const send = vi.fn().mockRejectedValueOnce(new Error('offline')).mockResolvedValue({})
    const writer = createWorkspaceWriter(send, error)
    writer.enqueue({ value: 1 })
    await expect(writer.flush()).rejects.toThrow('offline')
    expect(error).toHaveBeenCalled()
    await writer.retry()
    expect(send).toHaveBeenCalledTimes(2)
  })
})
