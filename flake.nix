{
  description = "Self-hosted HitKeep analytics";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.11";

  outputs = { self, nixpkgs }:
    let
      forEachSystem = nixpkgs.lib.genAttrs [ "x86_64-linux" "aarch64-linux" ];
    in
    {
      packages = forEachSystem (system: rec {
        hitkeep = nixpkgs.legacyPackages.${system}.callPackage ./nix/package.nix { };
        default = hitkeep;
      });

      apps = forEachSystem (system: {
        default = {
          type = "app";
          program = nixpkgs.lib.getExe self.packages.${system}.hitkeep;
        };
      });

      nixosModules.default = import ./nix/module.nix { inherit self; };

      checks = forEachSystem (system: {
        inherit (self.packages.${system}) hitkeep;
      } // nixpkgs.lib.optionalAttrs (system == "x86_64-linux") {
        nixos = nixpkgs.legacyPackages.${system}.callPackage ./nix/test.nix {
          module = self.nixosModules.default;
        };
      });
    };
}
