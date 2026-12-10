/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { act, renderHook } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'

import {
  getDirectTopUpStatus,
  requestAlipayDirectPayment,
  requestWxpayDirectPayment,
} from '../../api'
import { useDirectPayment } from '../use-direct-payment'

vi.mock('../../api', () => ({
  requestAlipayDirectPayment: vi.fn(),
  requestWxpayDirectPayment: vi.fn(),
  getDirectTopUpStatus: vi.fn(),
  isApiSuccess: (response: { success?: boolean; message?: string }) =>
    response.success === true || response.message === 'success',
}))

afterEach(() => {
  vi.clearAllMocks()
  vi.useRealTimers()
})

test('a custom pay request replaces the wallet amount endpoints and normalizes the quoted money', async () => {
  const { result } = renderHook(() => useDirectPayment())
  const paid = await act(async () =>
    result.current.processDirectPayment(0, 'alipay_direct', {
      payRequest: async () => ({
        success: true,
        data: {
          qrcode: 'https://qr.example/alipay',
          trade_no: 'SUB1',
          money: '12.50',
        },
      }),
    })
  )

  expect(paid).toBe(true)
  expect(requestAlipayDirectPayment).not.toHaveBeenCalled()
  expect(result.current.dialog).toEqual({
    open: true,
    paymentType: 'alipay_direct',
    qrcode: 'https://qr.example/alipay',
    tradeNo: 'SUB1',
    money: 12.5,
  })
})

test('a confirmed payment during polling closes the dialog and fires onPaid once', async () => {
  vi.useFakeTimers()
  vi.mocked(getDirectTopUpStatus).mockResolvedValue({
    success: true,
    data: { trade_no: 'SUB1', status: 'success', paid: true, money: 12.5 },
  })
  const onPaid = vi.fn()
  const { result, unmount } = renderHook(() => useDirectPayment())

  await act(async () =>
    result.current.processDirectPayment(0, 'wxpay_direct', {
      onPaid,
      payRequest: async () => ({
        success: true,
        data: {
          qrcode: 'weixin://wxpay/abc',
          trade_no: 'SUB1',
          money: '12.50',
        },
      }),
    })
  )
  await act(async () => {
    await vi.advanceTimersByTimeAsync(2100)
  })

  expect(onPaid).toHaveBeenCalledTimes(1)
  expect(result.current.dialog.open).toBe(false)
  unmount()
})

test('a failed custom pay request keeps the dialog closed and reports failure', async () => {
  const { result } = renderHook(() => useDirectPayment())
  const paid = await act(async () =>
    result.current.processDirectPayment(0, 'alipay_direct', {
      payRequest: async () => ({ success: false, message: 'invalid request' }),
    })
  )

  expect(paid).toBe(false)
  expect(result.current.dialog.open).toBe(false)
})

test('the wallet amount path still targets the direct endpoints when no pay request is set', async () => {
  vi.mocked(requestAlipayDirectPayment).mockResolvedValue({
    success: true,
    data: {
      qrcode: 'https://qr.example/wallet',
      trade_no: 'USR1NO1',
      money: 10,
    },
  })
  const { result } = renderHook(() => useDirectPayment())
  const paid = await act(async () =>
    result.current.processDirectPayment(10, 'alipay_direct')
  )

  expect(paid).toBe(true)
  expect(requestAlipayDirectPayment).toHaveBeenCalledWith({ amount: 10 })
  expect(requestWxpayDirectPayment).not.toHaveBeenCalled()
})
