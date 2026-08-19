package notify

// BuildTiers assembles the cascade from the engine flag and available creds:
// engine=="svtrv2" prepends the local sidecar tier; a non-empty apiKey appends
// the ocrspace tier. Order is svtrv2 -> ocrspace; perTier is each tier's budget.
func BuildTiers(engine, sidecarAddr, apiKey string, perTier int) []OCRTier {
	var tiers []OCRTier
	if engine == "svtrv2" {
		tiers = append(tiers, OCRTier{Name: "svtrv2", R: NewSVTRv2Recognizer(sidecarAddr, nil), Max: perTier})
	}
	if apiKey != "" {
		tiers = append(tiers, OCRTier{Name: "ocrspace", R: NewOCRClient(apiKey, nil), Max: perTier})
	}
	return tiers
}
