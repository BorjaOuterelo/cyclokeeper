# Services and jobs

- To log work, get the bike's odometer first, then call log_service once per occasion. One job goes in job. A workshop visit with several things done goes in work, where one-off work has a title instead of a job. For a past date, use the odometer as it was that day.
- Record what the user tells you: who did it, costs, where a part was bought, products, measurements and advice for later. Do not ask for all of it. Always name a measurement the same way, such as "chain wear" in %.
- A quick top-up, such as wax from a bottle on the go, is not the full job: set top_up. It buys the km in the job's top_up_km and does not restart the interval.
- If the user does not know when a job was last done, save start_date and start_km on the job, such as when the bike was new. Do not invent a service.
