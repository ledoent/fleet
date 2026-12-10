# Authorization for the Ledo patch module.
#
# input.action    "read" (see status, history, config) or "patch" (run actions)
# input.subject   {"global_role": "<role or empty>", "email": "<lowercase>"}
# input.operators lowercase emails from the patch config file
package ledo.patch

default allow := false

# Anyone with a global role can see update status: it is the same inventory
# data the Hosts and Software pages already show them.
allow if {
	input.action == "read"
	input.subject.global_role != ""
}

# Global admins hold the patch permission.
allow if {
	input.action == "patch"
	input.subject.global_role == "admin"
}

# So do the operators named in the reviewed config file, provided they have a
# global role at all (an empty role means no access to the Fleet UI).
allow if {
	input.action == "patch"
	input.subject.global_role != ""
	input.subject.email in {lower(e) | some e in input.operators}
}
