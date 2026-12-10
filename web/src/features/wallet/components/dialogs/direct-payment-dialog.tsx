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
import { QRCodeSVG } from 'qrcode.react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'

import { formatCurrency, getPaymentIcon } from '../../lib'

interface DirectPaymentDialogProps {
  open: boolean
  paymentType: string
  qrcode: string
  money: number
  onOpenChange: (open: boolean) => void
}

/**
 * In-site QR code dialog for native Alipay / WeChat direct payments.
 * Order settlement is confirmed by status polling in useDirectPayment.
 */
export function DirectPaymentDialog(props: DirectPaymentDialogProps) {
  const { t } = useTranslation()

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Scan QR code to pay')}
      description={t(
        'Open the Alipay or WeChat app, scan the code and confirm the payment'
      )}
      contentClassName='sm:max-w-sm'
      footer={
        <Button
          variant='outline'
          onClick={() => props.onOpenChange(false)}
        >
          {t('Close')}
        </Button>
      }
    >
      <div className='flex flex-col items-center gap-4'>
        <QRCodeSVG
          value={props.qrcode}
          size={220}
          className='rounded-md border p-2'
        />
        <div className='text-muted-foreground flex items-center gap-2 text-sm'>
          {getPaymentIcon(props.paymentType, 'h-4 w-4')}
          <span>
            {t('You Pay')}: {formatCurrency(props.money)}
          </span>
        </div>
      </div>
    </Dialog>
  )
}