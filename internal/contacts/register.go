package contacts

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// RegisterTools registers all Contacts tools with the MCP server.
func RegisterTools(s *mcp.Server) {
	// === Contacts Read Operations (Phase 1) ===

	// contacts_list - List contacts
	s.AddTool(common.NewTool("contacts_list",
		common.WithDescription("List contacts from Google Contacts."),
		common.WithNumber("page_size", common.Description("Maximum contacts to return (1-1000, default 100)")),
		common.WithPageToken(),
		common.WithString("sort_order", common.Description("Sort order: LAST_MODIFIED_ASCENDING, LAST_MODIFIED_DESCENDING, FIRST_NAME_ASCENDING, LAST_NAME_ASCENDING")),
		common.WithAccountParam(),
	), common.Guard(HandleContactsList))

	// contacts_get - Get contact details
	s.AddTool(common.NewTool("contacts_get",
		common.WithDescription("Get full details for a contact."),
		common.WithString("resource_name", common.Required(), common.Description("Contact resource name (e.g., 'people/c123456')")),
		common.WithAccountParam(),
	), common.Guard(HandleContactsGet))

	// contacts_search - Search contacts
	s.AddTool(common.NewTool("contacts_search",
		common.WithDescription("Search contacts by name, email, or phone number."),
		common.WithString("query", common.Required(), common.Description("Search query (matches name, email, phone)")),
		common.WithNumber("page_size", common.Description("Maximum results (1-30, default 30)")),
		common.WithAccountParam(),
	), common.Guard(HandleContactsSearch))

	// === Contacts Write Operations (Phase 2) ===

	// contacts_create - Create a contact
	s.AddTool(common.NewTool("contacts_create",
		common.WithDescription("Create a new contact."),
		common.WithString("given_name", common.Required(), common.Description("First name")),
		common.WithString("family_name", common.Description("Last name")),
		common.WithString("email", common.Description("Email address")),
		common.WithString("phone", common.Description("Phone number")),
		common.WithString("company", common.Description("Company name")),
		common.WithString("job_title", common.Description("Job title")),
		common.WithString("notes", common.Description("Notes/biography")),
		common.WithAccountParam(),
	), common.Guard(HandleContactsCreate))

	// contacts_update - Update a contact
	s.AddTool(common.NewTool("contacts_update",
		common.WithDescription("Update an existing contact. Only provided fields are updated."),
		common.WithString("resource_name", common.Required(), common.Description("Contact resource name (e.g., 'people/c123456')")),
		common.WithString("given_name", common.Description("First name")),
		common.WithString("family_name", common.Description("Last name")),
		common.WithString("email", common.Description("Email address")),
		common.WithString("phone", common.Description("Phone number")),
		common.WithString("company", common.Description("Company name")),
		common.WithString("job_title", common.Description("Job title")),
		common.WithString("notes", common.Description("Notes/biography")),
		common.WithAccountParam(),
	), common.Guard(HandleContactsUpdate))

	// contacts_delete - Delete a contact
	s.AddTool(common.NewTool("contacts_delete",
		common.WithDescription("Delete a contact."),
		common.WithString("resource_name", common.Required(), common.Description("Contact resource name (e.g., 'people/c123456')")),
		common.WithAccountParam(),
	), common.Guard(HandleContactsDelete))

	// === Contact Groups (Phase 3) ===

	// contacts_list_groups - List contact groups
	s.AddTool(common.NewTool("contacts_list_groups",
		common.WithDescription("List all contact groups (labels)."),
		common.WithNumber("page_size", common.Description("Maximum groups to return (1-200, default 100)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleContactsListGroups))

	// contacts_get_group - Get contact group details
	s.AddTool(common.NewTool("contacts_get_group",
		common.WithDescription("Get details for a contact group including member list."),
		common.WithString("resource_name", common.Required(), common.Description("Group resource name (e.g., 'contactGroups/123')")),
		common.WithNumber("max_members", common.Description("Maximum members to return (default: all)")),
		common.WithAccountParam(),
	), common.Guard(HandleContactsGetGroup))

	// contacts_create_group - Create a contact group
	s.AddTool(common.NewTool("contacts_create_group",
		common.WithDescription("Create a new contact group (label)."),
		common.WithString("name", common.Required(), common.Description("Group name")),
		common.WithAccountParam(),
	), common.Guard(HandleContactsCreateGroup))

	// contacts_update_group - Update a contact group
	s.AddTool(common.NewTool("contacts_update_group",
		common.WithDescription("Rename a contact group."),
		common.WithString("resource_name", common.Required(), common.Description("Group resource name (e.g., 'contactGroups/123')")),
		common.WithString("name", common.Required(), common.Description("New group name")),
		common.WithAccountParam(),
	), common.Guard(HandleContactsUpdateGroup))

	// contacts_delete_group - Delete a contact group
	s.AddTool(common.NewTool("contacts_delete_group",
		common.WithDescription("Delete a contact group."),
		common.WithString("resource_name", common.Required(), common.Description("Group resource name (e.g., 'contactGroups/123')")),
		common.WithAccountParam(),
	), common.Guard(HandleContactsDeleteGroup))

	// contacts_modify_group_members - Add/remove members from a group
	s.AddTool(common.NewTool("contacts_modify_group_members",
		common.WithDescription("Add or remove contacts from a contact group."),
		common.WithString("resource_name", common.Required(), common.Description("Group resource name (e.g., 'contactGroups/123')")),
		common.WithArray("add_members", common.Description("Contact resource names to add")),
		common.WithArray("remove_members", common.Description("Contact resource names to remove")),
		common.WithAccountParam(),
	), common.Guard(HandleContactsModifyGroupMembers))
}
