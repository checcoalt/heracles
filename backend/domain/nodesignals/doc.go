// Package nodesignals reads a node's signals from its code: a Python
// script's SENSORS, ACTUATORS, INPUTS and OUTPUTS constants (read by a
// literal-only parser, never run), an FMU's input and output variables, and
// an OpenPLC program's located variables. Resolve writes them into a
// validated scenario before the deploy rules run, reporting the nodes whose
// code does not say.
package nodesignals
