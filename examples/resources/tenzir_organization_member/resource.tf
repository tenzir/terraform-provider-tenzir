# Replace the old resource block; use its actual address (Terraform 1.7+).
removed {
  from = tenzir_organization_member.terraform
  lifecycle {
    destroy = false
  }
}
