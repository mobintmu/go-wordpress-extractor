package extract

import (
	"encoding/json"
	"math/big"
	"net/url"
	"sort"
	"strings"

	"go-wordpress/internal/fetch"
	"go-wordpress/internal/siteconfig"
)

func (s *Service) finishChannel3(resp *Response, data *fetch.Channel3Product, target *url.URL) *Response {
	product := &Product{
		Title: strings.TrimSpace(data.Title),
		URL:   target.String(),
		Price: Price{State: PriceUnknown},
	}
	if desc := strings.TrimSpace(data.Description); desc != "" {
		product.Description = &desc
	}
	for _, feature := range data.Features {
		if feature := strings.TrimSpace(feature); feature != "" {
			product.Features = append(product.Features, feature)
		}
	}
	for _, image := range data.Images {
		raw := strings.TrimSpace(image.URL)
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			continue
		}
		if image.Main || product.ImageURL == nil {
			product.ImageURL = &raw
		}
		if image.Main {
			break
		}
	}
	keys := make([]string, 0, len(data.StructuredAttributes))
	for key := range data.StructuredAttributes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		name := strings.TrimSpace(key)
		if name == "" {
			continue
		}
		for _, raw := range data.StructuredAttributes[key] {
			if value := strings.TrimSpace(raw); value != "" {
				product.Specs = append(product.Specs, Spec{Name: name, Value: value})
			}
		}
	}

	merchant := channel3Merchant(target.Hostname())
	for _, offer := range data.Offers {
		if channel3Merchant(offer.Domain) != merchant {
			continue
		}
		switch offer.Availability {
		case "InStock":
			product.Price.State = PriceAvailable
		case "OutOfStock":
			product.Price.State = PriceOutOfStock
		}
		currency := strings.ToUpper(strings.TrimSpace(offer.Price.Currency))
		product.Price.Current = structuredAmount(offer.Price.Current, currency)
		product.Price.Regular = structuredAmount(offer.Price.Regular, currency)
		if product.Price.Current != nil || product.Price.Regular != nil {
			product.Price.Currency = currency
		}
		break
	}

	return finishStructuredProduct(resp, product, ReasonNotInChannel3Response)
}

func finishStructuredProduct(resp *Response, product *Product, reason string) *Response {
	resp.Status = StatusSuccess
	resp.Product = product
	for _, field := range []struct {
		name    string
		missing bool
	}{
		{siteconfig.FieldTitle, product.Title == ""},
		{siteconfig.FieldImageURL, product.ImageURL == nil},
		{siteconfig.FieldDescription, product.Description == nil},
		{FieldPrice, product.Price.Current == nil},
		{FieldAvailability, product.Price.State == PriceUnknown},
		{FieldSpecs, len(product.Specs) == 0},
	} {
		if field.missing {
			resp.UnavailableFields = append(resp.UnavailableFields, UnavailableField{
				Field: field.name, Reason: reason,
				Message: unavailableMessage(field.name, reason),
			})
		}
	}
	resp.Completeness = completeness(resp.UnavailableFields)
	return resp
}

func channel3Merchant(host string) string {
	return strings.TrimPrefix(siteconfig.NormalizeHost(strings.TrimSpace(host)), "www.")
}

func structuredAmount(amount json.Number, currency string) *int64 {
	units := int64(1)
	switch currency {
	case CurrencyUSD, CurrencyEUR:
		units = 100
	case CurrencyIRT:
		// IRT already expresses the price in toman.
	default:
		return nil
	}
	// Bound the decimal input and exponent before performing exact arithmetic.
	approx, err := amount.Float64()
	if err != nil || approx <= 0 || approx >= 1e19 || len(amount) > 64 {
		return nil
	}
	value, ok := new(big.Rat).SetString(string(amount))
	if !ok {
		return nil
	}
	value.Mul(value, big.NewRat(units, 1))
	if !value.IsInt() || !value.Num().IsInt64() {
		return nil
	}
	n := value.Num().Int64()
	return &n
}
