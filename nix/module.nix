{ self }:
{ config, lib, pkgs, ... }:
let
  cfg = config.services.hitkeep;
  inherit (lib) mkOption types;
  state = "/var/lib/hitkeep";
in
{
  options.services.hitkeep = {
    enable = lib.mkEnableOption "self-hosted HitKeep analytics";
    package = lib.mkPackageOption self.packages.${pkgs.stdenv.hostPlatform.system} "hitkeep" {
      pkgsText = "hitkeep.packages.${pkgs.stdenv.hostPlatform.system}";
    };
    port = mkOption {
      type = types.ints.between 1 65535;
      default = 8080;
      description = ''
        HTTP port on the IPv4 loopback interface. Ports below 1024 grant
        the service `CAP_NET_BIND_SERVICE`.
      '';
    };
    publicUrl = mkOption {
      type = types.strMatching "https?://[^/?#[:space:]]+";
      default = "http://localhost:${toString cfg.port}";
      defaultText = lib.literalExpression ''"http://localhost:''${toString config.services.hitkeep.port}"'';
      example = "https://analytics.example.org";
      description = "Public origin used for links and redirects, without a trailing slash.";
    };
    trustedProxies = mkOption {
      type = types.listOf types.nonEmptyStr;
      default = [ ];
      example = [ "127.0.0.1/32" ];
      description = "Proxy CIDRs trusted when reading X-Forwarded-For from right to left. By default no proxy is trusted.";
    };
    jwtSecretFile = mkOption {
      type = types.externalPath;
      example = "/run/secrets/hitkeep-jwt";
      description = "Path outside the Nix store to a persistent key containing 64 hexadecimal characters.";
    };
  };

  config = lib.mkIf cfg.enable {
    systemd.services.hitkeep = {
      description = "HitKeep web analytics";
      wantedBy = [ "multi-user.target" ];
      after = [ "network.target" ];
      environment = {
        HITKEEP_HTTP_ADDR = "127.0.0.1:${toString cfg.port}";
        HITKEEP_BIND_ADDR = "127.0.0.1:7946";
        HITKEEP_PUBLIC_URL = cfg.publicUrl;
        HITKEEP_DB_PATH = "${state}/hitkeep.db";
        HITKEEP_DATA_PATH = state;
        HITKEEP_ARCHIVE_PATH = "${state}/archive";
      };
      serviceConfig = {
        DynamicUser = true;
        AmbientCapabilities = lib.optional (cfg.port < 1024) "CAP_NET_BIND_SERVICE";
        StateDirectory = "hitkeep";
        StateDirectoryMode = "0700";
        # DynamicUser's id-mapped state is noexec. Only DuckDB's disposable
        # libraries need executable mappings. The 0700 parent and the unit's
        # mount namespace keep this root-owned tmpfs private to the service.
        TemporaryFileSystem = [ "${state}/.duckdb/extensions:exec,nosuid,nodev,mode=1777" ];
        WorkingDirectory = state;
        UMask = "0077";
        PrivateTmp = true;
        ProtectHome = true;
        NoNewPrivileges = true;
        Restart = "on-failure";
        RestartPreventExitStatus = 78;
        LoadCredential = [ "jwt-secret:${cfg.jwtSecretFile}" ];
      };
      # An empty secret generates a new key at each start. Reject it, extra
      # lines and embedded NULs before passing the key to the server.
      script = ''
        pattern=$'^[[:xdigit:]]{64}\n?$'
        if IFS= read -r -d "" key < "$CREDENTIALS_DIRECTORY/jwt-secret" || ! [[ $key =~ $pattern ]]; then
          echo "Expected a 64-digit hexadecimal HitKeep JWT key" >&2
          exit 78
        fi
        export HITKEEP_JWT_SECRET="''${key%$'\n'}"
        # An explicit empty flag also clears any trusted proxies set in YAML.
        exec ${lib.getExe cfg.package} ${lib.escapeShellArg "--trusted-proxies=${lib.concatStringsSep "," cfg.trustedProxies}"}
      '';
    };
  };
}
