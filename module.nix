# carbonctl as a sandboxed service: it owns the printer, serves its API and
# MCP on loopback, and may reach the printer and nothing else off this
# machine.
self:
{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.services.carbonctl;
in
{
  options.services.carbonctl = {
    enable = lib.mkEnableOption "carbonctl, the server that owns an Elegoo Centauri Carbon";
    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
      defaultText = lib.literalExpression "carbonctl.packages.\${system}.default";
      description = "The carbonctl package.";
    };
    printer = lib.mkOption {
      type = lib.types.str;
      example = "192.168.1.50";
      description = "The printer's address. The service may reach nothing else off this machine.";
    };
    port = lib.mkOption {
      type = lib.types.port;
      default = 9086;
      description = "Loopback port of the API; MCP is at /mcp on it.";
    };
    allowedHosts = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [ "print.example.com" ];
      description = "Host names, besides loopback, that the API answers to, such as the one a proxy on this machine serves it under. A request for any other name is refused.";
    };
    user = lib.mkOption {
      type = lib.types.str;
      default = "carbonctl";
      readOnly = true;
      description = "The user the service runs as, for a firewall rule that lets only it reach the printer.";
    };
    telemetryEndpoint = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "http://127.0.0.1:4318";
      description = "OTLP over HTTP collector for traces, metrics and logs. Without one, only the journal gets the logs.";
    };
  };

  config = lib.mkIf cfg.enable {
    environment.systemPackages = [ cfg.package ];
    environment.sessionVariables.CARBONCTL_SERVER = "http://127.0.0.1:${toString cfg.port}";

    users.users.${cfg.user} = {
      isSystemUser = true;
      group = cfg.user;
    };
    users.groups.${cfg.user} = { };

    systemd.services.carbonctl = {
      description = "carbonctl, the server that owns the 3D printer";
      wantedBy = [ "multi-user.target" ];
      after = [ "network-online.target" ];
      wants = [ "network-online.target" ];
      environment = lib.optionalAttrs (cfg.telemetryEndpoint != null) {
        OTEL_EXPORTER_OTLP_ENDPOINT = cfg.telemetryEndpoint;
      };
      serviceConfig = {
        ExecStart = lib.escapeShellArgs (
          [
            (lib.getExe cfg.package)
            "serve"
            "--listen"
            "127.0.0.1:${toString cfg.port}"
            "--printer"
            cfg.printer
            "--state-directory"
            "/var/lib/carbonctl"
          ]
          ++ lib.concatMap (name: [
            "--allowed-host"
            name
          ]) cfg.allowedHosts
        );
        User = cfg.user;
        Group = cfg.user;
        StateDirectory = "carbonctl";
        Restart = "on-failure";
        RestartSec = 5;
        ProtectSystem = "strict";
        ProtectHome = true;
        PrivateTmp = true;
        PrivateDevices = true;
        NoNewPrivileges = true;
        CapabilityBoundingSet = "";
        RestrictAddressFamilies = [
          "AF_INET"
          "AF_INET6"
        ];
        # Its clients and the collector on this machine, and the printer.
        IPAddressDeny = "any";
        IPAddressAllow = [
          "localhost"
          cfg.printer
        ];
      };
    };
  };
}
