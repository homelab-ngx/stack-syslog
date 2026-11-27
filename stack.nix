{ lib, syslog-relay, ... }:
{
  # The homelab daemon's base module makes this a container, sets the
  # hostname, time zone and stateVersion, and hands in the address. The host
  # module opens 1514/tcp and 1514/udp, the targets of the manifest's port
  # grants, so there is no firewall setting here.

  # ── The relay ───────────────────────────────────────────────────────────
  users.users.syslog = {
    isSystemUser = true;
    group = "syslog";
  };
  users.groups.syslog = { };

  systemd.services.syslog = {
    description = "Syslog receiver that writes to the journal";
    wantedBy = [ "multi-user.target" ];
    after = [ "network.target" ];
    serviceConfig = {
      ExecStart = lib.getExe syslog-relay;
      User = "syslog";
      Group = "syslog";
      # One line per message on stdout, each starting with <severity>, so
      # journald gives every message its own priority.
      StandardOutput = "journal";
      StandardError = "journal";
      SyslogLevelPrefix = true;
      Restart = "always";
      RestartSec = "5s";

      NoNewPrivileges = true;
      CapabilityBoundingSet = "";
      ProtectSystem = "strict";
      ProtectHome = true;
      PrivateTmp = true;
      RestrictAddressFamilies = [ "AF_INET" "AF_INET6" ];
      RestrictNamespaces = true;
      LockPersonality = true;
      MemoryDenyWriteExecute = true;
      SystemCallArchitectures = "native";
    };
  };

  # The stack's journal is the log store. It lives in the stack's root
  # (/var/log/journal), where the host can read it with the stack stopped.
  services.journald.settings.Journal = {
    Storage = "persistent";
    SystemMaxUse = "1G";
    MaxRetentionSec = "90day";
  };
}
