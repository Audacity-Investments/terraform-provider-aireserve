# Import by the mapping id (from list_scim_group_mappings or the
# aireserve_scim_group_mappings data source). keep_members is not read back;
# declare it after the import.
terraform import aireserve_scim_group_mapping.engineering <mapping-id>
