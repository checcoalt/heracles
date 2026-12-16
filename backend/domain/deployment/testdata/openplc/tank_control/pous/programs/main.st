(* The tank level controller TestOpenPLCBridgeRealImage runs: a hysteresis
   that starts the pump below 3 and stops it above 7. level_tenths, the level
   in tenths as a DINT, proves the bridge reads a typed (non-default) slot. This folder is an
   OpenPLC Editor v4.3 project; the test zips it and the framework compiles it
   inside the openplc-runner image. *)
PROGRAM main
  VAR
    level AT %ID0 : REAL;
    inflow AT %QD0 : REAL;
    pump_on AT %QX0.0 : BOOL;
    level_tenths AT %QD1 : DINT;
  END_VAR

  level_tenths := REAL_TO_DINT(level * 10.0);

  IF level < 3.0 THEN
    pump_on := TRUE;
  ELSIF level > 7.0 THEN
    pump_on := FALSE;
  END_IF;

  IF pump_on THEN
    inflow := 2.0;
  ELSE
    inflow := 0.0;
  END_IF;
END_PROGRAM
