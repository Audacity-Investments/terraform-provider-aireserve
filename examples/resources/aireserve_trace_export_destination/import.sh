# The secret is never read back; set `secret_wo` and `secret_wo_version` after import
# to rotate it.
terraform import aireserve_trace_export_destination.honeycomb <destination-id>
