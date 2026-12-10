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
import i18next from 'i18next'
import { useState, useCallback, useRef, useEffect } from 'react'
import { toast } from 'sonner'

import { handleServerError } from '@/lib/handle-server-error'

import {
  requestAlipayDirectPayment,
  requestWxpayDirectPayment,
  getDirectTopUpStatus,
  isApiSuccess,
} from '../api'
import { isAlipayDirectPayment } from '../lib'

interface DirectPaymentDialogState {
  open: boolean
  paymentType: string
  qrcode: string
  tradeNo: string
  money: number
}

const DIRECT_DIALOG_CLOSED: DirectPaymentDialogState = {
  open: false,
  paymentType: '',
  qrcode: '',
  tradeNo: '',
  money: 0,
}

const DIRECT_POLL_INTERVAL_MS = 2000
const DIRECT_POLL_TIMEOUT_MS = 5 * 60 * 1000

/** Structural payload returned by any direct-payment request endpoint */
interface DirectPaymentRequestResponse {
  success?: boolean
  message?: string
  data?: {
    qrcode?: string
    trade_no?: string
    money?: number | string
  }
}

interface DirectPaymentOptions {
  /** Called once when the backend confirms the order is paid */
  onPaid?: () => void
  /**
   * Custom pay request (e.g. subscription orders). When set it replaces the
   * wallet amount-based endpoints; the returned payload must carry the same
   * qrcode / trade_no fields.
   */
  payRequest?: () => Promise<DirectPaymentRequestResponse>
}

/**
 * Hook for native Alipay / WeChat direct payments. Shows an in-site QR
 * code dialog and polls the order status until the backend confirms payment.
 */
export function useDirectPayment() {
  const [processing, setProcessing] = useState(false)
  const [dialog, setDialog] =
    useState<DirectPaymentDialogState>(DIRECT_DIALOG_CLOSED)
  const pollTimerRef = useRef<number | null>(null)

  const stopPolling = useCallback(() => {
    if (pollTimerRef.current !== null) {
      window.clearTimeout(pollTimerRef.current)
      pollTimerRef.current = null
    }
  }, [])

  const closeDirectPaymentDialog = useCallback(() => {
    stopPolling()
    setDialog(DIRECT_DIALOG_CLOSED)
  }, [stopPolling])

  useEffect(() => stopPolling, [stopPolling])

  const startPolling = useCallback(
    (tradeNo: string, options?: DirectPaymentOptions) => {
      stopPolling()
      const startedAt = Date.now()
      const poll = async () => {
        try {
          const response = await getDirectTopUpStatus(tradeNo)
          if (isApiSuccess(response) && response.data?.paid) {
            toast.success(i18next.t('Payment successful'))
            options?.onPaid?.()
            setDialog(DIRECT_DIALOG_CLOSED)
            return
          }
        } catch {
          // Transient network error while polling — keep retrying
        }
        if (Date.now() - startedAt >= DIRECT_POLL_TIMEOUT_MS) {
          toast.error(
            i18next.t(
              'Payment status check timed out. Please check your order history.'
            )
          )
          setDialog(DIRECT_DIALOG_CLOSED)
          return
        }
        pollTimerRef.current = window.setTimeout(poll, DIRECT_POLL_INTERVAL_MS)
      }
      pollTimerRef.current = window.setTimeout(poll, DIRECT_POLL_INTERVAL_MS)
    },
    [stopPolling]
  )

  const processDirectPayment = useCallback(
    async (
      topupAmount: number,
      paymentType: string,
      options?: DirectPaymentOptions
    ) => {
      setProcessing(true)
      try {
        let response: DirectPaymentRequestResponse
        if (options?.payRequest) {
          response = await options.payRequest()
        } else {
          const amount = Math.floor(topupAmount)
          response = isAlipayDirectPayment(paymentType)
            ? await requestAlipayDirectPayment({ amount })
            : await requestWxpayDirectPayment({ amount })
        }

        if (
          !isApiSuccess(response) ||
          !response.data?.qrcode ||
          !response.data.trade_no
        ) {
          handleServerError(response, i18next.t('Payment request failed'))
          return false
        }

        setDialog({
          open: true,
          paymentType,
          qrcode: response.data.qrcode,
          tradeNo: response.data.trade_no ?? '',
          money: Number(response.data.money ?? 0),
        })
        startPolling(response.data.trade_no, options)
        return true
      } catch (error) {
        handleServerError(error, i18next.t('Payment request failed'))
        return false
      } finally {
        setProcessing(false)
      }
    },
    [startPolling]
  )

  return {
    processing,
    dialog,
    processDirectPayment,
    closeDirectPaymentDialog,
  }
}
