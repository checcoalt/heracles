// Package vmimage tells what a file of the vm image library is from its
// first bytes: its format, what a vm node can use it as (the disk it boots,
// a kernel QEMU loads, a USB stick) and, when a role is missing, why and
// what fixes it. It is pure: the caller reads the header and passes the
// bytes. The rules follow what qemu-runner launches: a disk is always
// opened as a qcow2, a kernel is handed to QEMU's -kernel, and a USB image
// is attached raw.
package vmimage
