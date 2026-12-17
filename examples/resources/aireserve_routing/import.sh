# Import reads all routing settings. On the next apply, omitting an imported
# byo_endpoint removes the endpoint; omitting default_model_id restores the
# platform default. Declare the current values to keep them and review the plan.
# Omit router to leave it unmanaged, or include the enrolled_catalog_ids,
# blocked_catalog_ids and instructions you want to keep.
terraform import aireserve_routing.org organization
