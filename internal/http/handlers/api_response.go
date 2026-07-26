package handlers

type APIResponse[T any] struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

type EmptyData struct{}

type TokenPayload struct {
	Chain           string `json:"chain"`
	ContractAddress string `json:"contract_address"`
	Decimals        int    `json:"decimals"`
	LogoSrc         string `json:"logo_src"`
	Name            string `json:"name"`
	Symbol          string `json:"symbol"`
	TokenAddress    string `json:"token_address"`
}
