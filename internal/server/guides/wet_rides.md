# Wet and muddy rides

- They strip wax and wear brake pads sooner. The answers of save_odometers and list_due list in ask_about the saved rides that nobody has said were wet or dry. Rides that are not saved are not in it, so look at the ride source too, from the last waxing on. If it gives rain, or the title or description mentions rain or mud, ask the user once whether the bike got wet or muddy. The weather alone is no proof. If you cannot ask, say that the ride may have been wet, and save nothing.
- Wet means rain, standing water or mud that reached the chain. A light spray or a damp road is not wet: save it as not wet, with the user's words.
- After a wet ride, tell the user to dry the chain and wax it again soon, or top it up if they cannot, because a waxed chain can rust. When list_due shows wet km on a waxing job, repeat this even if the job is not due.
- Save the answer with save_rides, whether yes or no, with the id of the ride if ask_about gave one: the source's weather as it is, and what the user said in their own words in note. Also save a ride the user calls wet unasked.
- A job with wet_factor counts each wet km as that many km, so list_due makes it due sooner. The real km never change: do not adjust an odometer for the weather. If the waxing or brake pad job of a bike with wet rides has no wet_factor, offer 3 for waxing and 2 for brake pads as a first guess.
