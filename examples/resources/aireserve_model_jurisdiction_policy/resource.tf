resource "aireserve_model_jurisdiction_policy" "org" {
  allowed_origin_countries   = ["FR", "US"]
  allowed_processing_regions = ["US"]
}

# An empty set removes that restriction. Destroy leaves both sets in place.
