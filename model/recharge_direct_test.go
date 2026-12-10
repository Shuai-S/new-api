package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRechargeDirectCreditsQuotaExactlyOnce(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 601, 0)
	order := createEpayTestOrder(t, user.Id, "DIRECTTESTONCE", PaymentProviderAlipayDirect, common.TopUpStatusPending)

	alreadyDone, err := RechargeDirect(order.TradeNo, PaymentProviderAlipayDirect, "GWID1", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, 2*500000, getUserQuotaForPaymentGuardTest(t, user.Id))

	reloaded := GetTopUpByTradeNo(order.TradeNo)
	require.NotNil(t, reloaded)
	assert.Equal(t, common.TopUpStatusSuccess, reloaded.Status)
	assert.Equal(t, "GWID1", reloaded.GatewayTradeNo)
	assert.NotZero(t, reloaded.CompleteTime)

	alreadyDone, err = RechargeDirect(order.TradeNo, PaymentProviderAlipayDirect, "GWID1", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	assert.Equal(t, 2*500000, getUserQuotaForPaymentGuardTest(t, user.Id))
}

func TestRechargeDirectRejectsForeignAndInvalidOrders(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 602, 7)

	t.Run("order from another payment provider", func(t *testing.T) {
		order := createEpayTestOrder(t, user.Id, "DIRECTFOREIGN", PaymentProviderEpay, common.TopUpStatusPending)
		_, err := RechargeDirect(order.TradeNo, PaymentProviderAlipayDirect, "", "127.0.0.1")
		assert.ErrorIs(t, err, ErrPaymentMethodMismatch)
		assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})

	t.Run("missing order", func(t *testing.T) {
		_, err := RechargeDirect("DIRECTMISSING", PaymentProviderAlipayDirect, "", "127.0.0.1")
		assert.ErrorIs(t, err, ErrTopUpNotFound)
	})

	t.Run("empty trade no", func(t *testing.T) {
		_, err := RechargeDirect("", PaymentProviderAlipayDirect, "", "127.0.0.1")
		require.Error(t, err)
		assert.Equal(t, "payment order number not provided", err.Error())
	})

	t.Run("order that is not pending", func(t *testing.T) {
		order := createEpayTestOrder(t, user.Id, "DIRECTEXPIRED", PaymentProviderWxpayDirect, common.TopUpStatusExpired)
		_, err := RechargeDirect(order.TradeNo, PaymentProviderWxpayDirect, "", "127.0.0.1")
		assert.ErrorIs(t, err, ErrTopUpStatusInvalid)
		assert.Equal(t, common.TopUpStatusExpired, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})

	t.Run("provider outside the direct whitelist", func(t *testing.T) {
		_, err := RechargeDirect("DIRECTWHITELIST", "balance", "", "127.0.0.1")
		assert.ErrorIs(t, err, ErrPaymentMethodMismatch)
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})
}

func TestGetTopUpByTradeNoAndUserScopesToOwner(t *testing.T) {
	truncateTables(t)

	user := insertUserForPaymentGuardTest(t, 603, 0)
	order := createEpayTestOrder(t, user.Id, "DIRECTOWNER", PaymentProviderAlipayDirect, common.TopUpStatusPending)

	owned, err := GetTopUpByTradeNoAndUser(order.TradeNo, user.Id)
	require.NoError(t, err)
	require.NotNil(t, owned)
	assert.Equal(t, order.TradeNo, owned.TradeNo)

	other, err := GetTopUpByTradeNoAndUser(order.TradeNo, user.Id+1)
	require.Error(t, err)
	assert.Nil(t, other)
}
