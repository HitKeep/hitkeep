{ testers, openssl, module }:
testers.runNixOSTest {
  name = "hitkeep";
  nodes.machine = { ... }: {
    imports = [ module ];
    virtualisation = {
      memorySize = 4096;
      cores = 2;
    };
    boot.kernel.sysctl."net.ipv4.ip_unprivileged_port_start" = 1024;
    services.hitkeep = {
      enable = true;
      port = 80;
      jwtSecretFile = "/run/hitkeep-test-key";
    };
    systemd.services.hitkeep-test-key = {
      requiredBy = [ "hitkeep.service" ];
      before = [ "hitkeep.service" ];
      serviceConfig = {
        Type = "oneshot";
        RemainAfterExit = true;
        UMask = "0077";
      };
      script = "${openssl}/bin/openssl rand -hex 32 > /run/hitkeep-test-key";
    };
  };

  testScript = ''
    url = "http://127.0.0.1:80"
    ready = f"curl -fsS {url}/readyz | grep -Fx ok"
    machine.wait_for_unit("hitkeep.service")
    machine.wait_until_succeeds(ready)
    for port in (80, 7946, 4150, 4151):
        listeners = machine.succeed(f"ss -H -ltn 'sport = :{port}' | awk '{{print $4}}'")
        assert listeners.strip() == f"127.0.0.1:{port}", listeners

    machine.succeed(f"curl -fsS {url}/ | grep -F '<app-root'")
    for asset in ("hk.js", "hk-vitals.js"):
        mime = machine.succeed(f"curl -fsS -o /tmp/{asset} -w '%{{content_type}}' {url}/{asset}")
        assert "javascript" in mime, mime
        machine.succeed(f"test -s /tmp/{asset}")

    machine.succeed("test -s /var/lib/hitkeep/hitkeep.db")
    machine.succeed("touch /var/lib/hitkeep/marker; systemctl restart hitkeep.service")
    machine.wait_until_succeeds(ready)
    machine.succeed("test -f /var/lib/hitkeep/marker")

    machine.succeed("systemctl stop hitkeep.service; truncate -s 0 /run/hitkeep-test-key")
    machine.execute("systemctl start hitkeep.service")
    machine.wait_until_succeeds("systemctl is-failed hitkeep.service")
    machine.succeed("systemctl show -p ExecMainStatus --value hitkeep.service | grep -Fx 78")
    machine.fail(ready)
  '';
}
