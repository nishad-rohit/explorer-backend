package utils

import (
	"fmt"
	"strings"
)

// App error codes enumeration.
// These integers go into your JSON response body: { code: xxx }

type ErrorCode = int

const (
	ErrorCodeReturnSuccess ErrorCode = 0
	ErrorCodeReturnError   ErrorCode = -1

	// 400xx — Validation & Bad Input
	ErrorCodeInvalidInput       ErrorCode = 40000 // Missing or invalid fields
	ErrorCodeInvalidAddress     ErrorCode = 40001
	ErrorCodeInvalidChainID     ErrorCode = 40002
	ErrorCodeInvalidWalletID    ErrorCode = 40003
	ErrorCodeInvalidSignature   ErrorCode = 40004
	ErrorCodeInvalidPagination  ErrorCode = 40005
	ErrorCodeInvalidAmount      ErrorCode = 40006
	ErrorCodeAddressNotVerified ErrorCode = 40007

	// 401xx — Auth Errors
	ErrorCodeUnauthorized ErrorCode = 40100
	ErrorCodeInvalidToken ErrorCode = 40101
	ErrorCodeExpiredToken ErrorCode = 40102
	ErrorCodeInvalidIndex ErrorCode = 40103 // Missing or invalid fields

	// 403xx — Permission Errors
	ErrorCodeForbidden ErrorCode = 40300

	// 404xx — Resource Not Found
	ErrorCodeNotFound            ErrorCode = 40400
	ErrorCodeWalletNotFound      ErrorCode = 40401
	ErrorCodeUserNotFound        ErrorCode = 40402
	ErrorCodeTransactionNotFound ErrorCode = 40403
	ErrorCodeMethodNotFound      ErrorCode = 40404
	ErrorCodeBadRequest          ErrorCode = 40405
	ErrorChainIdNotFound         ErrorCode = 40406
	ErrorChainIdNotMatched       ErrorCode = 40407
	ErrorTokenNotFound           ErrorCode = 40408

	// 409xx — Conflict
	ErrorCodeAlreadyExists   ErrorCode = 40900
	ErrorCodeDuplicateWallet ErrorCode = 40901
	ErrorCodeDuplicateLabel  ErrorCode = 40902

	// 422xx — Data Semantic Errors
	ErrorCodeUnprocessable    ErrorCode = 42200
	ErrorCodeUnsupportedChain ErrorCode = 42201

	// 500xx — Internal / DB / RPC
	ErrorCodeInternalServer     ErrorCode = 50000
	ErrorCodeDBError            ErrorCode = 50001
	ErrorCodeRPCCallError       ErrorCode = 50002
	ErrorCodeServiceUnavailable ErrorCode = 50003
	ErrorCodeTimeout            ErrorCode = 50004
	ErrorCodeCMCClientError     ErrorCode = 50005

	// 600xx - Adapter Error
	ErrorCodeAdapterNotFound ErrorCode = 60000
	ErrorCodeBroadcast       ErrorCode = 60001
)

var ErrorMessages = map[ErrorCode]string{
	// 400xx
	ErrorCodeInvalidInput:      "Invalid input data",
	ErrorCodeInvalidAddress:    "Invalid address format",
	ErrorCodeInvalidChainID:    "Unsupported or invalid chain ID",
	ErrorCodeInvalidWalletID:   "Invalid wallet ID",
	ErrorCodeInvalidSignature:  "Invalid signature",
	ErrorCodeInvalidPagination: "Invalid pagination values",
	ErrorCodeInvalidAmount:     "Invalid amount",

	// 401xx
	ErrorCodeUnauthorized: "Unauthorized access",
	ErrorCodeInvalidToken: "Invalid token",
	ErrorCodeExpiredToken: "Token has expired",

	// 403xx
	ErrorCodeForbidden: "Access forbidden",

	// 404xx
	ErrorCodeNotFound:            "Resource not found",
	ErrorCodeWalletNotFound:      "Wallet not found",
	ErrorCodeUserNotFound:        "User not found",
	ErrorCodeTransactionNotFound: "Transaction not found",
	ErrorCodeMethodNotFound:      "Method not found",
	ErrorCodeBadRequest:          "Bad request",

	// 409xx
	ErrorCodeAlreadyExists:   "Resource already exists",
	ErrorCodeDuplicateWallet: "Wallet already exists",
	ErrorCodeDuplicateLabel:  "Duplicate label",

	// 422xx
	ErrorCodeUnprocessable:    "Unprocessable request",
	ErrorCodeUnsupportedChain: "Unsupported chain",

	// 500xx
	ErrorCodeInternalServer:     "Internal server error",
	ErrorCodeDBError:            "Database error",
	ErrorCodeRPCCallError:       "RPC call failed",
	ErrorCodeServiceUnavailable: "Service unavailable",
	ErrorCodeTimeout:            "Operation timed out",

	// 600xx
	ErrorCodeAdapterNotFound: "Adapter not found",
	ErrorCodeBroadcast:       "Broadcast error",
	ErrorChainIdNotFound:     "chainID, to, amount are required",
}

func FormatError(code ErrorCode, err error) string {
	base := ErrorMessages[code]

	if err == nil {
		return base
	}

	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return base
	}

	return fmt.Sprintf("%s: %s", base, msg)
}
