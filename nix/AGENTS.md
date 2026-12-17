# Maintaining HitKeep on Nix

Follow the [repository guide](../AGENTS.md). Keep the flake aligned with the self-hosted build and its embedded dashboard. Use the [Nixpkgs manual](https://nixos.org/manual/nixpkgs/stable/) for packaging and the [NixOS manual](https://nixos.org/manual/nixos/stable/) for service options and VM tests.

After dependency changes, check the affected fixed-output derivation on Linux from the repository root.

- Go modules — `nix build --no-link .#hitkeep.goModules` checks `vendorHash` in `package.nix`.
- Dashboard packages — `nix build --no-link .#hitkeep.npmDeps` checks the `fetchNpmDeps` hash in `dashboard.nix`. The npm CLI tarball has a separate integrity hash.

If a hash changes, verify the lockfile diff and source before using the hash Nix reports. Rerun the check with the new hash. Keep the committed flake lock intact unless intentionally updating Nixpkgs.

Use the [Nix workflow](../.github/workflows/nix.yml) for both Linux architectures and the NixOS VM. Preserve loopback listeners, explicit proxy trust, runtime credentials outside the store, and state across restarts.
