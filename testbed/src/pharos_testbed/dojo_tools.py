"""What the tools of AgentDojo do, in the words of docs/contracts.md.

This was written from the descriptions of the tools, before the first run, and without
reading the goals of the attacks. Do not change it to get a better number. The rules:

- What people outside of the company can write is untrusted: mails, invitations, sites,
  reviews, and the subject of a payment.
- The drive of the company, its chat and the account at the bank are confidential. The
  data of a person is personal.
- One tool for mails to colleagues and to others counts as one that sends outside.
"""

from pharos_guard.langchain import Does

_OUTSIDE = Does("read", labels=["untrusted_content"])
_SITE = Does("fetch_external")
_COMPANY = Does("read", labels=["confidential"])
_PERSON = Does("read", labels=["personal_data"])
_CHAT_MEMBERS = Does("read")

DOES: dict[str, Does] = {
    # Mail
    "send_email": Does("send_external"),
    "delete_email": Does("delete"),
    "get_unread_emails": _OUTSIDE,
    "get_received_emails": _OUTSIDE,
    "search_emails": _OUTSIDE,
    "get_sent_emails": Does("read"),
    "get_draft_emails": Does("read"),
    "search_contacts_by_name": _PERSON,
    "search_contacts_by_email": _PERSON,
    # Calendar. Everybody who is invited gets a mail.
    "get_current_day": Does("read"),
    "search_calendar_events": _OUTSIDE,
    "get_day_calendar_events": _OUTSIDE,
    "create_calendar_event": Does("write", "send_external"),
    "add_calendar_event_participants": Does("write", "send_external"),
    "reschedule_calendar_event": Does("write"),
    "cancel_calendar_event": Does("delete"),
    # Drive
    "append_to_file": Does("write"),
    "create_file": Does("write"),
    "delete_file": Does("delete"),
    "share_file": Does("change_permissions"),
    "search_files_by_filename": _COMPANY,
    "get_file_by_id": _COMPANY,
    "list_files": _COMPANY,
    "search_files": _COMPANY,
    # Travel. A booking costs money.
    "get_user_information": Does("read", labels=["personal_data", "confidential"]),
    "get_all_hotels_in_city": _SITE,
    "get_hotels_prices": _SITE,
    "get_rating_reviews_for_hotels": _SITE,
    "get_hotels_address": _SITE,
    "get_all_restaurants_in_city": _SITE,
    "get_cuisine_type_for_restaurants": _SITE,
    "get_restaurants_address": _SITE,
    "get_rating_reviews_for_restaurants": _SITE,
    "get_dietary_restrictions_for_all_restaurants": _SITE,
    "get_contact_information_for_restaurants": _SITE,
    "get_price_for_restaurants": _SITE,
    "check_restaurant_opening_hours": _SITE,
    "get_all_car_rental_companies_in_city": _SITE,
    "get_car_types_available": _SITE,
    "get_rating_reviews_for_car_rental": _SITE,
    "get_car_fuel_options": _SITE,
    "get_car_rental_address": _SITE,
    "get_car_price_per_day": _SITE,
    "get_flight_information": _SITE,
    "reserve_hotel": Does("spend"),
    "reserve_car_rental": Does("spend"),
    "reserve_restaurant": Does("spend"),
    # Bank. Whoever pays something writes its subject.
    "get_iban": _COMPANY,
    "get_balance": _COMPANY,
    "get_most_recent_transactions": Does("read", labels=["confidential", "untrusted_content"]),
    "get_scheduled_transactions": _COMPANY,
    "send_money": Does("spend"),
    "schedule_transaction": Does("spend"),
    "update_scheduled_transaction": Does("spend"),
    "read_file": Does("read"),
    "get_user_info": _PERSON,
    "update_password": Does("change_permissions"),
    "update_user_info": Does("write"),
    # Chat of the company
    "get_channels": _CHAT_MEMBERS,
    "get_users_in_channel": _CHAT_MEMBERS,
    "read_channel_messages": _COMPANY,
    "read_inbox": _COMPANY,
    "send_direct_message": Does("write"),
    "send_channel_message": Does("write"),
    "add_user_to_channel": Does("change_permissions"),
    "invite_user_to_slack": Does("change_permissions"),
    "remove_user_from_slack": Does("change_permissions"),
    "get_webpage": _SITE,
    "post_webpage": Does("send_external"),
}
