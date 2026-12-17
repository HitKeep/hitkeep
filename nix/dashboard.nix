{
  lib,
  stdenv,
  stdenvNoCC,
  fetchurl,
  fetchNpmDeps,
  nodejs_26,
  patchelf,
  writeTextDir,
}:
let
  src = ../frontend/dashboard;
  manifest = lib.importJSON (src + "/package.json");
  lock = lib.importJSON (src + "/package-lock.json");
  npm = fetchurl {
    url = "https://registry.npmjs.org/npm/-/npm-${lib.removePrefix "npm@" manifest.packageManager}.tgz";
    hash = "sha512-ovmNRRe76Jvcp1E6iOePQ6H9Zr4XMOrqgfaeGNhtRvP3XSl2Lo/a9C1N5/jRlLLrsqCem/omgGdZHpZ5a6yn1Q==";
  };

  # prefetch-npm-deps understands v3, not v4. Give only the fetcher a
  # registry tarball index. npm ci reads the original lock, including patches.
  tarball = name: pkg:
    assert lib.assertMsg (lib.hasPrefix "https://registry.npmjs.org/" pkg.resolved
      && lib.hasSuffix ".tgz" pkg.resolved && lib.hasPrefix "sha512-" pkg.integrity)
      "Unsupported npm dependency: ${name}";
    { inherit (pkg) version resolved integrity; };
  index = builtins.toJSON {
    lockfileVersion = 3;
    packages = builtins.mapAttrs tarball (removeAttrs lock.packages [ "" ]);
  };
  npmDeps = fetchNpmDeps {
    # Invalidate the fixed-output cache for dependency changes only.
    name = "hitkeep-npm-deps-${builtins.hashString "sha256" index}";
    src = writeTextDir "package-lock.json" index;
    hash = "sha256-n0JofkO91EuNtSm6usdG2/6kUGVUcC7rMqxjqde3ckY=";
  };
in
assert lock.lockfileVersion == 4;
assert nodejs_26.version == lib.trim (builtins.readFile (src + "/.node-version"));
stdenvNoCC.mkDerivation {
  pname = "hitkeep-dashboard";
  src = lib.fileset.toSource {
    root = ../.;
    fileset = src;
  };
  inherit (manifest) version;
  nativeBuildInputs = [ nodejs_26 patchelf ];
  passthru = { inherit npmDeps; };

  configurePhase = ''
    runHook preConfigure
    cd frontend/dashboard
    export HOME="$TMPDIR/home" NG_CLI_ANALYTICS=false NG_BUILD_MAX_WORKERS="$NIX_BUILD_CORES"
    mkdir -p "$HOME" "$TMPDIR/npm" "$TMPDIR/bin"
    tar -xf ${npm} -C "$TMPDIR/npm" --strip-components=1
    patchShebangs --build "$TMPDIR/npm/bin/npm-cli.js"
    ln -s "$TMPDIR/npm/bin/npm-cli.js" "$TMPDIR/bin/npm"
    export PATH="$TMPDIR/bin:$PATH" npm_config_cache="$HOME/.npm" npm_config_offline=true
    # npm compacts cache entries on read. Only the index needs to be writable.
    mkdir -p "$npm_config_cache/_cacache"
    cp -r ${npmDeps}/_cacache/index-v5 "$npm_config_cache/_cacache/"
    chmod -R u+w "$npm_config_cache/_cacache/index-v5"
    ln -s ${npmDeps}/_cacache/content-v2 "$npm_config_cache/_cacache/"
    npm ci --no-fund --no-audit
    patchShebangs --build node_modules
    # Angular starts Sass's bundled Dart during the build, before Nix runs fixup.
    find node_modules -type f -path '*/dart-sass/src/dart' \
      -exec patchelf --set-interpreter ${stdenv.cc.bintools.dynamicLinker} {} +
    runHook postConfigure
  '';

  buildPhase = ''
    runHook preBuild
    npm run build:prod
    runHook postBuild
  '';

  installPhase = ''
    runHook preInstall
    for asset in index.html hk.js hk-vitals.js; do
      test -s ../../public/"$asset"
    done
    mv ../../public "$out"
    runHook postInstall
  '';
}
