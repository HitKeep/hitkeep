{
  lib,
  buildGo127Module,
  go_1_27,
  fetchurl,
  callPackage,
}:
let
  # go.mod requires a patch release newer than the one in the locked nixpkgs.
  go = go_1_27.overrideAttrs (final: _: {
    version = "1.27.5";
    src = fetchurl {
      url = "https://go.dev/dl/go${final.version}.src.tar.gz";
      sha256 = "72b8bac669666b1a72706f0703babf8936f316183afd4cdc479adb2a59b34779";
    };
  });
  buildGoModule = buildGo127Module.override { inherit go; };
  dashboard = callPackage ./dashboard.nix { };
  catalog = lib.importJSON ../devtool/catalog.json;
  variant = lib.findSingle (v: v.id == "self-hosted")
    (throw "Missing self-hosted variant") (throw "Duplicate self-hosted variant") catalog.variants;
  tags = variant.build_tags;
  version = (lib.importJSON ../.release-please-manifest.json).".";
in
buildGoModule {
  pname = "hitkeep";
  inherit version tags;
  passthru = { inherit (dashboard) npmDeps; };
  src = lib.fileset.toSource {
    root = ../.;
    fileset = lib.fileset.difference ../. (lib.fileset.unions [
      ../frontend ../.github ../.agents ../nix ../flake.nix ../flake.lock
    ]);
  };

  # Keep the native DuckDB archives and fetch only from the module graph.
  proxyVendor = true;
  goSum = ../go.sum;
  vendorHash = "sha256-FyFQ6LhTtsM+B/ka0R5bP1RAfvQEjnpko9Id8fzPYPo=";
  overrideModAttrs = _: _: {
    src = lib.fileset.toSource {
      root = ../.;
      fileset = lib.fileset.unions [ ../go.mod ../go.sum ];
    };
  };

  env.CGO_ENABLED = 1;
  subPackages = [ "cmd/hitkeep" ];
  ldflags = [ "-s" "-w" "-X hitkeep/cmd.Version=v${version}" ];
  postConfigure = ''
    cp -r ${dashboard}/. public/
    go run ./duckdbextensions/update -check
  '';

  checkPhase = ''
    runHook preCheck
    go test -v -count=1 -tags ${lib.concatStringsSep "," tags} \
      -run '^TestBundledExtensionsLoadOffline$' ./database | tee test.log
    grep -F -- '--- PASS: TestBundledExtensionsLoadOffline ' test.log
    runHook postCheck
  '';
  postInstall = ''
    install -Dm644 -t "$out/share/doc/hitkeep" LICENSE NOTICE duckdbextensions/LICENSE.*
  '';
  doInstallCheck = true;
  installCheckPhase = ''
    runHook preInstallCheck
    test "$("$out/bin/hitkeep" --version)" = 'v${version}'
    runHook postInstallCheck
  '';

  meta = {
    description = "Self-hosted web analytics with an embedded dashboard";
    homepage = "https://hitkeep.com";
    license = lib.licenses.mit;
    mainProgram = "hitkeep";
    platforms = [ "x86_64-linux" "aarch64-linux" ];
  };
}
