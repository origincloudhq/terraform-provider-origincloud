# A role binding is imported by its full resource name, or its relative one.
# Its name says whether it is an organization's or a project's.
terraform import origincloud_iam_role_binding.auditor //iam.origincloudapis.eu/organizations/my-org-123/roleBindings/rb-1a2b3c
terraform import origincloud_iam_role_binding.ci_project projects/my-project-123/roleBindings/rb-4d5e6f
