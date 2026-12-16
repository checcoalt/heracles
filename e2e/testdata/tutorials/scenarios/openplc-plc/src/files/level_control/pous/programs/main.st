(* Level control in Structured Text: a PI controller that holds the tank at
   0.5 m by opening the inflow valve, the same loop as Closing the Loop.
   The task runs every 20 ms (project.json), so each scan integrates over DT.
   This folder is an OpenPLC Editor v4.3 project; level_control.zip beside it
   is the same folder zipped, the file the scenario runs. *)
PROGRAM main
  VAR
    level AT %ID0 : REAL;
    inflow AT %QD0 : REAL;
  END_VAR
  VAR
    setpoint : REAL := 0.5;
    kp : REAL := 0.3;
    ki : REAL := 0.03;
    dt : REAL := 0.02;
    out_max : REAL := 0.05;
    integral : REAL := 0.0;
    error : REAL;
    command : REAL;
  END_VAR

  error := setpoint - level;
  command := kp * error + ki * (integral + error * dt);

  (* Clamp to what the valve can deliver; integrate only while unsaturated,
     so the integral never charges past the valve's limits (anti-windup). *)
  IF command > out_max THEN
    inflow := out_max;
  ELSIF command < 0.0 THEN
    inflow := 0.0;
  ELSE
    inflow := command;
    integral := integral + error * dt;
  END_IF;
END_PROGRAM
